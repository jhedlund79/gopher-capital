package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strings"
)

// SessionCookie carries proof of the API token for requests a browser
// cannot add a header to (links, the event stream). It holds an HMAC of a
// fixed label keyed by the token, never the token itself.
const SessionCookie = "gopher_session"

func sessionValue(token string) string {
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte("gopher-capital dashboard session v1"))
	return hex.EncodeToString(m.Sum(nil))
}

func setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: sessionValue(token), Path: "/api/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode})
}

// readAuthOpen are GETs that stay open with read auth on: the health
// check (heartbeat tools, launchd scripts) and the local token handshake.
var readAuthOpen = map[string]bool{"/api/v1/health": true, "/api/v1/auth/local-token": true}

// signedIn checks the bearer token or the session cookie.
func signedIn(r *http.Request, token string) bool {
	if token == "" {
		return false
	}
	if got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok &&
		subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1 {
		return true
	}
	c, err := r.Cookie(SessionCookie)
	return err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(sessionValue(token))) == 1
}

// requireReadAuth guards GET/HEAD requests under /api/ when enabled.
// State-changing requests are already guarded by RequireToken.
func requireReadAuth(enabled bool, token string, auditor Auditor, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if !enabled {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if (r.Method != http.MethodGet && r.Method != http.MethodHead) || !strings.HasPrefix(r.URL.Path, "/api/") || readAuthOpen[r.URL.Path] {
				next.ServeHTTP(w, r)
				return
			}
			if token == "" {
				deny(w, r, auditor, log, http.StatusForbidden, "API_READ_AUTH needs API_TOKEN to be set", "no_token_configured")
				return
			}
			if signedIn(r, token) {
				next.ServeHTTP(w, r)
				return
			}
			deny(w, r, auditor, log, http.StatusUnauthorized, "sign in: this server requires the API token for reads (API_READ_AUTH)", "read_auth")
		})
	}
}

// startSession sets the session cookie for a typed token (manual sign-in).
// POST, so RequireToken has already checked the bearer token.
func (s *server) startSession(w http.ResponseWriter, r *http.Request) {
	if s.o.APIToken != "" {
		setSessionCookie(w, s.o.APIToken)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "read_auth": s.o.ReadAuth})
}
