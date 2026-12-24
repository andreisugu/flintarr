package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const sigHeaderName = "X-Flintarr-Signature-256"

type capturedRequest struct {
	method      string
	contentType string
	title       string
	signature   string
	body        []byte
	hits        int
}

func newCaptureServer(t *testing.T, status int) (*httptest.Server, *capturedRequest) {
	t.Helper()
	cap := &capturedRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cap.hits++
		cap.method = r.Method
		cap.contentType = r.Header.Get("Content-Type")
		cap.title = r.Header.Get("Title")
		cap.signature = r.Header.Get(sigHeaderName)
		cap.body, _ = io.ReadAll(r.Body)
		w.WriteHeader(status)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)
	return srv, cap
}

func TestSendDiscord(t *testing.T) {
	srv, cap := newCaptureServer(t, http.StatusOK)
	n := New("discord", srv.URL)
	if !n.Enabled() {
		t.Fatal("discord notifier should be enabled")
	}
	if err := n.Send(context.Background(), "Deploy", "finished"); err != nil {
		t.Fatal(err)
	}
	if cap.hits != 1 {
		t.Fatalf("expected 1 request, got %d", cap.hits)
	}
	if cap.method != http.MethodPost {
		t.Errorf("method = %q, want POST", cap.method)
	}
	if cap.contentType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", cap.contentType)
	}
	var payload map[string]string
	if err := json.Unmarshal(cap.body, &payload); err != nil {
		t.Fatalf("discord body is not JSON: %v (%q)", err, cap.body)
	}
	if got, want := payload["content"], "**Deploy**\nfinished"; got != want {
		t.Errorf("content = %q, want %q", got, want)
	}
	if cap.signature != "" {
		t.Errorf("no secret configured, want no signature header, got %q", cap.signature)
	}
}

func TestSendNtfy(t *testing.T) {
	srv, cap := newCaptureServer(t, http.StatusOK)
	n := New("ntfy", srv.URL)
	if err := n.Send(context.Background(), "Deploy", "finished"); err != nil {
		t.Fatal(err)
	}
	if got := string(cap.body); got != "finished" {
		t.Errorf("ntfy body = %q, want raw text %q", got, "finished")
	}
	if cap.title != "Deploy" {
		t.Errorf("Title header = %q, want %q", cap.title, "Deploy")
	}
	if cap.signature != "" {
		t.Errorf("no secret configured, want no signature header, got %q", cap.signature)
	}
}

func TestSendWebhook(t *testing.T) {
	srv, cap := newCaptureServer(t, http.StatusOK)
	n := New("webhook", srv.URL)
	before := time.Now().UTC()
	if err := n.Send(context.Background(), "Deploy", "finished"); err != nil {
		t.Fatal(err)
	}
	if cap.contentType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", cap.contentType)
	}
	var payload struct {
		Event     string `json:"event"`
		Title     string `json:"title"`
		Body      string `json:"body"`
		Timestamp string `json:"timestamp"`
	}
	if err := json.Unmarshal(cap.body, &payload); err != nil {
		t.Fatalf("webhook body is not JSON: %v (%q)", err, cap.body)
	}
	if payload.Event != "notification" {
		t.Errorf("event = %q, want %q (Send uses the notification event)", payload.Event, "notification")
	}
	if payload.Title != "Deploy" || payload.Body != "finished" {
		t.Errorf("title/body = %q/%q, want Deploy/finished", payload.Title, payload.Body)
	}
	ts, err := time.Parse(time.RFC3339, payload.Timestamp)
	if err != nil {
		t.Fatalf("timestamp %q is not RFC3339: %v", payload.Timestamp, err)
	}
	if ts.Location() != time.UTC {
		t.Errorf("timestamp location = %v, want UTC", ts.Location())
	}
	if ts.Before(before.Add(-time.Second)) || ts.After(time.Now().UTC().Add(time.Second)) {
		t.Errorf("timestamp %v not within test window", ts)
	}
}

func TestSendEventCustomEvent(t *testing.T) {
	srv, cap := newCaptureServer(t, http.StatusOK)
	n := New("webhook", srv.URL)
	if err := n.SendEvent(context.Background(), "torrent.complete", "Done", "dexter"); err != nil {
		t.Fatal(err)
	}
	var payload map[string]string
	if err := json.Unmarshal(cap.body, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["event"] != "torrent.complete" {
		t.Errorf("event = %q, want %q", payload["event"], "torrent.complete")
	}
}

func TestSendApprise(t *testing.T) {
	srv, cap := newCaptureServer(t, http.StatusOK)
	n := New("apprise", srv.URL)
	if err := n.Send(context.Background(), "Deploy", "finished"); err != nil {
		t.Fatal(err)
	}
	if cap.contentType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", cap.contentType)
	}
	var payload map[string]string
	if err := json.Unmarshal(cap.body, &payload); err != nil {
		t.Fatalf("apprise body is not JSON: %v (%q)", err, cap.body)
	}
	if payload["title"] != "Deploy" || payload["body"] != "finished" || payload["type"] != "info" {
		t.Errorf("apprise payload = %v, want title/body/type=info", payload)
	}
}

func TestSignatureHeaderAttachedWhenSecretSet(t *testing.T) {
	for _, kind := range []string{"ntfy", "discord", "webhook", "apprise"} {
		t.Run(kind, func(t *testing.T) {
			srv, cap := newCaptureServer(t, http.StatusOK)
			n := NewWithSecret(kind, srv.URL, "secret123")
			if err := n.Send(context.Background(), "Deploy", "finished"); err != nil {
				t.Fatal(err)
			}
			if cap.signature == "" {
				t.Fatal("expected signature header when secret is set")
			}
			if want := SignPayload("secret123", cap.body); cap.signature != want {
				t.Errorf("signature = %q, want SignPayload over raw body %q", cap.signature, want)
			}
			if !VerifySignature("secret123", cap.body, cap.signature) {
				t.Error("VerifySignature should accept the attached signature")
			}
			if VerifySignature("wrong-secret", cap.body, cap.signature) {
				t.Error("VerifySignature should reject a wrong secret")
			}
		})
	}
}

func TestNoSignatureHeaderWithoutSecret(t *testing.T) {
	for _, kind := range []string{"ntfy", "discord", "webhook", "apprise"} {
		t.Run(kind, func(t *testing.T) {
			srv, cap := newCaptureServer(t, http.StatusOK)
			if err := New(kind, srv.URL).Send(context.Background(), "T", "B"); err != nil {
				t.Fatal(err)
			}
			if cap.signature != "" {
				t.Errorf("unexpected signature header %q without secret", cap.signature)
			}
		})
	}
}

func TestSignPayloadKnownVector(t *testing.T) {
	// Independent reference vector (Wikipedia HMAC-SHA256 example).
	got := SignPayload("key", []byte("The quick brown fox jumps over the lazy dog"))
	want := "sha256=f7bc83f430538424b13298e6aa6fb143ef4d59a14946175997479dbc2d1a3cd8"
	if got != want {
		t.Errorf("SignPayload = %q, want %q", got, want)
	}
	if !strings.HasPrefix(got, "sha256=") || len(got) != len("sha256=")+64 {
		t.Errorf("SignPayload format = %q, want sha256+64 hex chars", got)
	}
}

func TestVerifySignature(t *testing.T) {
	body := []byte("hello body")
	// Reference computed independently of SignPayload.
	mac := hmac.New(sha256.New, []byte("secret123"))
	mac.Write(body)
	good := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	if !VerifySignature("secret123", body, good) {
		t.Error("valid signature rejected")
	}
	if !VerifySignature("secret123", body, "  "+good+"\n") {
		t.Error("signature with surrounding whitespace should verify after trim")
	}
	if VerifySignature("secret123", []byte("tampered"), good) {
		t.Error("tampered body accepted")
	}
	if VerifySignature("other-secret", body, good) {
		t.Error("wrong secret accepted")
	}
	if VerifySignature("", body, good) {
		t.Error("empty secret must never verify")
	}
	if VerifySignature("secret123", body, "") {
		t.Error("empty header must never verify")
	}
	if VerifySignature("secret123", body, "   ") {
		t.Error("whitespace-only header must never verify")
	}
	if VerifySignature("secret123", body, "sha256=deadbeef") {
		t.Error("garbage signature accepted")
	}
	if VerifySignature("secret123", body, strings.ToUpper(good)) {
		t.Error("uppercased hex signature accepted (must be exact compare)")
	}
}

func TestEnabled(t *testing.T) {
	var nilNotifier *Notifier
	if nilNotifier.Enabled() {
		t.Error("nil notifier must be disabled")
	}
	url := "http://127.0.0.1:1/hook"
	cases := []struct {
		n    *Notifier
		want bool
	}{
		{New("ntfy", url), true},
		{New("discord", url), true},
		{New("webhook", url), true},
		{New("apprise", url), true},
		{New("NTFY", url), true},      // case-insensitive
		{New(" webhook ", url), true}, // trimmed
		{NewWithSecret("webhook", url, "s"), true},
		{New("", url), false},
		{New("slack", url), false},
		{New("ntfy", ""), false},
		{New("ntfy", "   "), false},
		{New("", ""), false},
	}
	for _, c := range cases {
		if got := c.n.Enabled(); got != c.want {
			t.Errorf("Enabled() = %v, want %v (kind=%q url=%q)", got, c.want, c.n.kind, c.n.url)
		}
	}
}

func TestSendDisabledIsNoop(t *testing.T) {
	srv, cap := newCaptureServer(t, http.StatusOK)
	// Unknown kind and empty URL must not hit the server and must not error.
	if err := New("slack", srv.URL).Send(context.Background(), "T", "B"); err != nil {
		t.Fatal(err)
	}
	if err := New("ntfy", "").Send(context.Background(), "T", "B"); err != nil {
		t.Fatal(err)
	}
	if err := New("ntfy", "").SendEvent(context.Background(), "e", "T", "B"); err != nil {
		t.Fatal(err)
	}
	var nilNotifier *Notifier
	if err := nilNotifier.Send(context.Background(), "T", "B"); err != nil {
		t.Fatal(err)
	}
	if cap.hits != 0 {
		t.Fatalf("disabled notifiers must not send requests, got %d hits", cap.hits)
	}
}

func TestSendHTTPErrorStatus(t *testing.T) {
	srv, _ := newCaptureServer(t, http.StatusInternalServerError)
	err := New("webhook", srv.URL).Send(context.Background(), "T", "B")
	if err == nil {
		t.Fatal("expected error for HTTP 500")
	}
	if !strings.Contains(err.Error(), "500") {
		t.Errorf("error should mention the status code, got: %v", err)
	}
}

func TestSendConnectionError(t *testing.T) {
	srv, _ := newCaptureServer(t, http.StatusOK)
	url := srv.URL
	srv.Close() // nothing listening anymore
	if err := New("ntfy", url).Send(context.Background(), "T", "B"); err == nil {
		t.Fatal("expected connection error")
	}
}
