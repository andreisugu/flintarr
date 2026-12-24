package search

import (
	"sync"
	"time"
)

const (
	breakerFailureThreshold = 2
	breakerBaseBackoff      = 30 * time.Second
	breakerMidBackoff       = 2 * time.Minute
	breakerLongBackoff      = 10 * time.Minute
	breakerMaxBackoff       = 30 * time.Minute
)

// BreakerState is the externally observable state of one indexer breaker.
type BreakerState struct {
	ConsecutiveFailures int       `json:"consecutive_failures"`
	Open                bool      `json:"open"`
	OpenUntil           time.Time `json:"open_until,omitempty"`
	LastError           string    `json:"last_error,omitempty"`
	LastSuccess         time.Time `json:"last_success,omitempty"`
}

// CircuitBreaker tracks per-indexer failures and temporarily opens a breaker
// with exponential backoff to avoid hammering failing indexers. It uses no
// background goroutines; expiry is evaluated lazily against the injected clock.
type CircuitBreaker struct {
	mu     sync.Mutex
	states map[string]*BreakerState
	now    func() time.Time
}

// NewCircuitBreaker creates an empty circuit breaker using time.Now as its clock.
func NewCircuitBreaker() *CircuitBreaker {
	return &CircuitBreaker{
		states: make(map[string]*BreakerState),
		now:    time.Now,
	}
}

func (b *CircuitBreaker) clock() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

func (b *CircuitBreaker) ensureLocked(id string) *BreakerState {
	if b.states == nil {
		b.states = make(map[string]*BreakerState)
	}
	st, ok := b.states[id]
	if !ok {
		st = &BreakerState{}
		b.states[id] = st
	}
	return st
}

func breakerBackoff(failures int) time.Duration {
	switch {
	case failures <= breakerFailureThreshold:
		return breakerBaseBackoff
	case failures == 3:
		return breakerMidBackoff
	case failures == 4:
		return breakerLongBackoff
	default:
		return breakerMaxBackoff
	}
}

// Allow reports whether a request may be attempted for id. When the breaker is
// open it returns false and the time until which it remains open. Once OpenUntil
// has passed, a half-open probe is allowed.
func (b *CircuitBreaker) Allow(id string) (bool, time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st, ok := b.states[id]
	if !ok || !st.Open {
		return true, time.Time{}
	}
	now := b.clock()
	if now.Before(st.OpenUntil) {
		return false, st.OpenUntil
	}
	return true, time.Time{}
}

// RecordSuccess closes the breaker for id and clears its failure history.
func (b *CircuitBreaker) RecordSuccess(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.clock()
	st := b.ensureLocked(id)
	st.ConsecutiveFailures = 0
	st.Open = false
	st.OpenUntil = time.Time{}
	st.LastError = ""
	st.LastSuccess = now
}

// RecordFailure increments the failure count for id and opens the breaker with
// exponential backoff once the threshold is reached.
func (b *CircuitBreaker) RecordFailure(id string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.clock()
	st := b.ensureLocked(id)
	st.ConsecutiveFailures++
	if err != nil {
		st.LastError = err.Error()
	} else {
		st.LastError = "unknown error"
	}
	if st.ConsecutiveFailures >= breakerFailureThreshold {
		st.Open = true
		st.OpenUntil = now.Add(breakerBackoff(st.ConsecutiveFailures))
	}
}

// Reset clears state for one indexer, or all indexers when id is empty.
func (b *CircuitBreaker) Reset(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if id == "" {
		b.states = make(map[string]*BreakerState)
		return
	}
	delete(b.states, id)
}

// Snapshot returns a copy of all breaker states with Open evaluated against
// the current clock so expired breakers appear closed.
func (b *CircuitBreaker) Snapshot() map[string]BreakerState {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.clock()
	out := make(map[string]BreakerState, len(b.states))
	for id, st := range b.states {
		cp := *st
		cp.Open = st.Open && now.Before(st.OpenUntil)
		out[id] = cp
	}
	return out
}
