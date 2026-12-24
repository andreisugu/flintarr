package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// signatureHeader carries the HMAC-SHA256 of the raw request body when a
// secret is configured, so receivers can verify the notification's origin.
const signatureHeader = "X-Flintarr-Signature-256"

type Notifier struct {
	kind   string
	url    string
	secret string
	client *http.Client
}

func New(kind, url string) *Notifier {
	return NewWithSecret(kind, url, "")
}

func NewWithSecret(kind, url, secret string) *Notifier {
	return &Notifier{
		kind:   strings.ToLower(strings.TrimSpace(kind)),
		url:    strings.TrimSpace(url),
		secret: secret,
		client: &http.Client{Timeout: 8 * time.Second},
	}
}

func (n *Notifier) Enabled() bool {
	if n == nil || n.url == "" {
		return false
	}
	switch n.kind {
	case "ntfy", "discord", "webhook", "apprise":
		return true
	}
	return false
}

func (n *Notifier) Send(ctx context.Context, title, body string) error {
	return n.SendEvent(ctx, "notification", title, body)
}

type discordPayload struct {
	Content string `json:"content"`
}

type webhookPayload struct {
	Event     string `json:"event"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Timestamp string `json:"timestamp"`
}

type apprisePayload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Type  string `json:"type"`
}

func (n *Notifier) SendEvent(ctx context.Context, event, title, body string) error {
	if !n.Enabled() {
		return nil
	}
	var raw []byte
	contentType := ""
	headers := map[string]string{}
	switch n.kind {
	case "discord":
		raw, _ = json.Marshal(discordPayload{Content: fmt.Sprintf("**%s**\n%s", title, body)})
		contentType = "application/json"
	case "ntfy":
		raw = []byte(body)
		headers["Title"] = title
	case "webhook":
		raw, _ = json.Marshal(webhookPayload{
			Event:     event,
			Title:     title,
			Body:      body,
			Timestamp: time.Now().UTC().Format(time.RFC3339),
		})
		contentType = "application/json"
	case "apprise":
		raw, _ = json.Marshal(apprisePayload{Title: title, Body: body, Type: "info"})
		contentType = "application/json"
	default:
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if n.secret != "" {
		req.Header.Set(signatureHeader, SignPayload(n.secret, raw))
	}
	resp, err := n.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("notify %s returned HTTP %d", n.kind, resp.StatusCode)
	}
	return nil
}

// SignPayload returns the signature header value for body: the string
// "sha256=" followed by the hex-encoded HMAC-SHA256 of body keyed by secret.
func SignPayload(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// VerifySignature reports whether sigHeader is the valid signature of body
// under secret. Empty secrets or headers never verify.
func VerifySignature(secret string, body []byte, sigHeader string) bool {
	sigHeader = strings.TrimSpace(sigHeader)
	if secret == "" || sigHeader == "" {
		return false
	}
	return hmac.Equal([]byte(SignPayload(secret, body)), []byte(sigHeader))
}
