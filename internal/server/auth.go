package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"html"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// parseTrustedProxies parses a comma-separated list of CIDR ranges or bare IPs
// into netip.Prefix values. Blank entries and unparseable values are skipped.
func parseTrustedProxies(raw string) []netip.Prefix {
	var out []netip.Prefix
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if p, err := netip.ParsePrefix(part); err == nil {
			out = append(out, p)
			continue
		}
		// Bare IP: append /32 for IPv4 or /128 for IPv6.
		if addr, err := netip.ParseAddr(part); err == nil {
			bits := 32
			if addr.Is6() {
				bits = 128
			}
			out = append(out, netip.PrefixFrom(addr, bits))
		}
	}
	return out
}

// isTrustedProxy reports whether the request's remote address falls within any
// trusted proxy CIDR.
func isTrustedProxy(r *http.Request, proxies []netip.Prefix) bool {
	if len(proxies) == 0 {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	for _, p := range proxies {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// isSecureRequest reports whether the request arrived over HTTPS, either
// directly (r.TLS != nil) or via a trusted proxy that set X-Forwarded-Proto.
func isSecureRequest(r *http.Request, proxies []netip.Prefix) bool {
	if r.TLS != nil {
		return true
	}
	return isTrustedProxy(r, proxies) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// loginRateLimiter is a tiny in-memory per-IP failed-login tracker. It is
// intentionally capped and pruned so memory stays bounded.
type loginRateLimiter struct {
	mu         sync.Mutex
	failures   map[string][]time.Time
	maxPerMin  int
	maxEntries int
}

func newLoginRateLimiter(maxPerMin, maxEntries int) *loginRateLimiter {
	if maxPerMin <= 0 {
		maxPerMin = 10
	}
	if maxEntries <= 0 {
		maxEntries = 256
	}
	return &loginRateLimiter{
		failures:   make(map[string][]time.Time, 16),
		maxPerMin:  maxPerMin,
		maxEntries: maxEntries,
	}
}

// allow reports whether a login attempt from ip may proceed. When the IP has
// exceeded maxPerMin failures in the last minute it returns false.
func (l *loginRateLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-time.Minute)
	// Prune old entries.
	for k, times := range l.failures {
		kept := times[:0]
		for _, t := range times {
			if t.After(cutoff) {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(l.failures, k)
		} else {
			l.failures[k] = kept
		}
	}
	// Hard cap on map size: evict arbitrary oldest key if full.
	if len(l.failures) >= l.maxEntries {
		if _, ok := l.failures[ip]; !ok {
			for k := range l.failures {
				delete(l.failures, k)
				break
			}
		}
	}
	times := l.failures[ip]
	recent := 0
	for _, t := range times {
		if t.After(cutoff) {
			recent++
		}
	}
	return recent < l.maxPerMin
}

// recordFailure registers a failed login attempt for ip.
func (l *loginRateLimiter) recordFailure(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failures[ip] = append(l.failures[ip], time.Now())
}

// reset clears failures for ip (used on successful login).
func (l *loginRateLimiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, ip)
}

// clientIP extracts the best-effort client IP from the request.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// authBypassPaths are always exempt from interactive auth.
var authBypassPaths = map[string]bool{
	"/api/health":             true,
	"/api/auth/login":         true,
	"/api/auth/logout":        true,
	"/api/hooks/torrent-done": true,
	"/manifest.json":          true,
	"/icon.svg":               true,
	"/css/app.css":            true,
}

// tokenHash computes the SHA-256 hash of a token, returned as a hex string.
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// sessionCookieName is the name of the session cookie set on login.
const sessionCookieName = "flintarr_session"

// validTokenReports checks whether the request carries a valid auth token,
// either via Authorization: Bearer header or the session cookie. Returns true
// when authenticated.
func (s *Server) validToken(r *http.Request) bool {
	if s.authTokenHash == "" {
		return false
	}
	// Authorization: Bearer <token>
	if auth := r.Header.Get("Authorization"); auth != "" {
		if strings.HasPrefix(auth, "Bearer ") {
			provided := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
			if subtle.ConstantTimeCompare([]byte(tokenHash(provided)), []byte(s.authTokenHash)) == 1 {
				return true
			}
		}
	}
	// Session cookie carries the hex-encoded token hash.
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		if subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.authTokenHash)) == 1 {
			return true
		}
	}
	return false
}

// wantsHTML reports whether the client explicitly accepts HTML.
func wantsHTML(r *http.Request) bool {
	accept := r.Header.Get("Accept")
	return strings.Contains(accept, "text/html")
}

// isArrCompatPath reports whether the path targets one of the *arr companion
// compatibility APIs (/sonarr, /radarr, /prowlarr, /bazarr, /seerr), which
// enforce their own X-Api-Key / ?apikey= authentication rather than web UI sessions.
func isArrCompatPath(p string) bool {
	return strings.HasPrefix(p, "/sonarr/") || p == "/sonarr" ||
		strings.HasPrefix(p, "/radarr/") || p == "/radarr" ||
		strings.HasPrefix(p, "/prowlarr/") || p == "/prowlarr" ||
		strings.HasPrefix(p, "/bazarr/") || p == "/bazarr" ||
		strings.HasPrefix(p, "/seerr/") || p == "/seerr" ||
		strings.HasPrefix(p, "/imageproxy/")
}

// isAPIPath reports whether the request path is under /api/ or an *arr compat API.
func isAPIPath(p string) bool {
	return strings.HasPrefix(p, "/api/") || isArrCompatPath(p)
}

// authMiddleware returns an http.Handler that enforces the configured auth mode.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path

		// Always-exempt routes.
		if authBypassPaths[path] || isArrCompatPath(path) {
			next.ServeHTTP(w, r)
			return
		}

		// /calendar.ics: exempt when AllowPublicICS, or valid ?token= in token mode.
		if path == "/calendar.ics" {
			if s.allowPublicICS {
				next.ServeHTTP(w, r)
				return
			}
			if s.authMode == "token" && s.authTokenHash != "" {
				if q := r.URL.Query().Get("token"); q != "" && subtle.ConstantTimeCompare([]byte(tokenHash(q)), []byte(s.authTokenHash)) == 1 {
					next.ServeHTTP(w, r)
					return
				}
			}
			// Fall through to normal auth check below.
		}

		switch s.authMode {
		case "none", "":
			next.ServeHTTP(w, r)
			return

		case "header":
			if !isTrustedProxy(r, s.trustedProxies) {
				s.writeAuthError(w, r, "untrusted proxy")
				return
			}
			if r.Header.Get(s.authHeader) == "" {
				s.writeAuthError(w, r, "missing auth header")
				return
			}
			next.ServeHTTP(w, r)
			return

		case "token":
			if s.validToken(r) {
				next.ServeHTTP(w, r)
				return
			}
			// Browser hitting a non-API GET page: serve the login form.
			if r.Method == http.MethodGet && !isAPIPath(path) && wantsHTML(r) {
				s.serveLoginPage(w, r)
				return
			}
			s.writeAuthError(w, r, "authentication required")
			return

		default:
			// Unknown mode: fail closed.
			s.writeAuthError(w, r, "invalid auth configuration")
			return
		}
	})
}

// writeAuthError writes a 401 in the appropriate format for the request type.
func (s *Server) writeAuthError(w http.ResponseWriter, r *http.Request, msg string) {
	if isAPIPath(r.URL.Path) {
		writeErr(w, http.StatusUnauthorized, msg)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte("401 Unauthorized"))
}

// serveLoginPage renders a minimal dark-mode login form with zero external deps.
func (s *Server) serveLoginPage(w http.ResponseWriter, r *http.Request) {
	base := s.basePath
	loginURL := base + "/api/auth/login"
	loginURLHTML := html.EscapeString(loginURL)
	loginURLJSON, _ := json.Marshal(loginURL)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="theme-color" content="#090d13">
<title>Flintarr — Sign In</title>
<style>
:root{color-scheme:dark}
*{box-sizing:border-box;margin:0;padding:0}
body{font-family:system-ui,-apple-system,sans-serif;background:#090d13;color:#e6edf3;display:flex;align-items:center;justify-content:center;min-height:100vh}
.card{background:#11181f;border:1px solid #1f2a35;border-radius:12px;padding:2rem;width:100%;max-width:340px}
h1{font-size:1.25rem;margin-bottom:.25rem}
.sub{color:#8b98a5;font-size:.85rem;margin-bottom:1.5rem}
input{width:100%;padding:.6rem .8rem;background:#0d1117;border:1px solid #1f2a35;border-radius:8px;color:#e6edf3;font-size:.95rem;margin-bottom:1rem;outline:none}
input:focus{border-color:#3b82f6}
button{width:100%;padding:.6rem;background:#3b82f6;color:#fff;border:none;border-radius:8px;font-size:.95rem;font-weight:600;cursor:pointer}
button:hover{background:#2563eb}
.err{color:#f87171;font-size:.85rem;margin-bottom:1rem;display:none}
</style>
</head>
<body>
<div class="card">
<h1>Flintarr</h1>
<div class="sub">Sign in to continue</div>
<div class="err" id="err">Invalid token</div>
<form id="f" method="post" action="` + loginURLHTML + `">
<input type="password" name="token" placeholder="Access token" autocomplete="current-password" required autofocus>
<button type="submit">Sign In</button>
</form>
</div>
<script>
document.getElementById('f').addEventListener('submit',async(e)=>{
e.preventDefault();
const r=await fetch(` + string(loginURLJSON) + `,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({token:document.querySelector('input').value})});
if(r.ok){location.reload()}else{document.getElementById('err').style.display='block'}
});
</script>
</body>
</html>`))
}

// handleAuthLogin processes POST /api/auth/login. Accepts JSON {"token":"..."}
// or form-encoded token=... and sets a session cookie on success.
func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if s.authMode != "token" || s.authTokenHash == "" {
		writeErr(w, http.StatusNotFound, "token auth is not enabled")
		return
	}
	ip := clientIP(r)
	if !s.loginLimiter.allow(ip) {
		writeErr(w, http.StatusTooManyRequests, "too many failed attempts; try again later")
		return
	}

	var token string
	ct := r.Header.Get("Content-Type")
	if strings.Contains(ct, "application/json") {
		var req struct {
			Token string `json:"token"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
			token = req.Token
		}
	} else {
		_ = r.ParseForm()
		token = r.Form.Get("token")
	}

	if token == "" || subtle.ConstantTimeCompare([]byte(tokenHash(token)), []byte(s.authTokenHash)) != 1 {
		s.loginLimiter.recordFailure(ip)
		writeErr(w, http.StatusUnauthorized, "invalid token")
		return
	}
	s.loginLimiter.reset(ip)

	secure := isSecureRequest(r, s.trustedProxies)
	cookiePath := s.basePath + "/"
	if cookiePath == "/" {
		cookiePath = "/"
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    s.authTokenHash,
		Path:     cookiePath,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   86400 * 30, // 30 days
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleAuthLogout processes POST /api/auth/logout by clearing the session cookie.
func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	cookiePath := s.basePath + "/"
	if cookiePath == "/" {
		cookiePath = "/"
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     cookiePath,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
