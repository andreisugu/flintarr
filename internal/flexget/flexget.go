package flexget

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// ErrJournaldUnavailable is returned by RecentLogs when journalctl is not
// present on the host (e.g. Windows or non-systemd Linux).
var ErrJournaldUnavailable = errors.New("journalctl not available on this host")

// SQLiteBool unmarshals both JSON booleans and SQLite 0/1 integers.
type SQLiteBool bool

func (b *SQLiteBool) UnmarshalJSON(raw []byte) error {
	s := strings.TrimSpace(string(raw))
	switch s {
	case "true", "1":
		*b = true
		return nil
	case "false", "0", "null":
		*b = false
		return nil
	default:
		return fmt.Errorf("invalid sqlite bool %q", s)
	}
}

type TaskRun struct {
	Task        string  `json:"task"`
	Start       string  `json:"start"`
	End         string  `json:"end"`
	Succeeded   int     `json:"succeeded"`
	Produced    int     `json:"produced"`
	Accepted    int     `json:"accepted"`
	Rejected    int     `json:"rejected"`
	Failed      int     `json:"failed"`
	AbortReason *string `json:"abort_reason"`
}

type HistoryEntry struct {
	ID       int    `json:"id"`
	Feed     string `json:"feed"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	Filename string `json:"filename"`
	Time     string `json:"time"`
	Details  string `json:"details"`
}

type ReleaseEntry struct {
	Series      string     `json:"series"`
	Identifier  string     `json:"identifier"`
	Season      int        `json:"season"`
	Number      int        `json:"number"`
	Title       string     `json:"title"`
	Quality     string     `json:"quality"`
	Downloaded  SQLiteBool `json:"downloaded"`
	ProperCount int        `json:"proper_count"`
	FirstSeen   string     `json:"first_seen"`
}

type FailedEntry struct {
	Title     string `json:"title"`
	URL       string `json:"url"`
	Time      string `json:"tof"`
	Reason    string `json:"reason"`
	Count     int    `json:"count"`
	RetryTime string `json:"retry_time"`
}

type HistoryResponse struct {
	Tasks    []TaskRun      `json:"tasks"`
	History  []HistoryEntry `json:"history"`
	Releases []ReleaseEntry `json:"releases"`
	Failed   []FailedEntry  `json:"failed"`
}

type RunResult struct {
	ExitCode int    `json:"exit_code"`
	Output   string `json:"output"`
	Duration string `json:"duration"`
}

type Runner struct {
	ctlPath string
	runMu   sync.Mutex
}

func New(ctlPath string) *Runner {
	return &Runner{ctlPath: ctlPath}
}

func (r *Runner) CheckFile(ctx context.Context, path string) error {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := r.command(cctx, "check-file", path)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("flexget validation failed: %s (%w)", strings.TrimSpace(string(out)), err)
	}
	return nil
}

func (r *Runner) Check(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := r.command(cctx, "check")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("flexget check failed: %s (%w)", strings.TrimSpace(string(out)), err)
	}
	return nil
}

func (r *Runner) RunNow(ctx context.Context) (RunResult, error) {
	r.runMu.Lock()
	defer r.runMu.Unlock()

	start := time.Now()
	cctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()

	cmd := r.command(cctx, "run")
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	res := RunResult{
		Output:   buf.String(),
		Duration: time.Since(start).Round(100 * time.Millisecond).String(),
	}
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			res.ExitCode = ee.ExitCode()
		} else {
			res.ExitCode = 1
		}
		return res, fmt.Errorf("flexget run failed: %w", err)
	}
	return res, nil
}

func (r *Runner) History(ctx context.Context) (*HistoryResponse, error) {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := r.command(cctx, "history-json")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("flexget history-json failed: %s (%w)", strings.TrimSpace(string(out)), err)
	}
	var resp HistoryResponse
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, fmt.Errorf("parse history-json: %w", err)
	}
	return &resp, nil
}
