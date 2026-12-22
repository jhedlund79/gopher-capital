package api

import (
	"net"
	"net/http"
	"strings"
)

// LocalTokenHeader must be sent with GET /api/v1/auth/local-token. A custom
// header makes any cross-origin browser request a CORS preflight, which this
// API never approves, so other websites cannot read the token.
const LocalTokenHeader = "X-Gopher-Capital-Dashboard"

// localToken hands the API token to the dashboard running on this machine so
// the user never has to paste it. It answers only same-origin browser
// requests addressed to a loopback host name (blocking DNS rebinding) that
// carry LocalTokenHeader. Anything that can make such a request can already
// read .env, so this does not weaken the token's purpose: keeping other
// websites and remote machines from changing state. Disable with
// DASHBOARD_AUTO_TOKEN=false.
func (s *server) localToken(w http.ResponseWriter, r *http.Request) {
	if !s.o.LocalToken {
		writeError(w, http.StatusForbidden, "automatic dashboard sign-in is disabled (DASHBOARD_AUTO_TOKEN=false)")
		return
	}
	if r.Header.Get(LocalTokenHeader) != "1" || !loopbackHost(r.Host) || !loopbackRemote(r.RemoteAddr) || !sameOriginRequest(r) {
		s.o.Logger.Warn("local token refused", "host", r.Host, "origin", r.Header.Get("Origin"), "remote", r.RemoteAddr)
		writeError(w, http.StatusForbidden, "the API token is only provided to the dashboard on this computer")
		return
	}
	if s.o.ReadAuth && s.o.APIToken != "" {
		setSessionCookie(w, s.o.APIToken)
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": s.o.APIToken, "configured": s.o.APIToken != ""})
}

// loopbackRemote checks the connection's real peer address: the Host
// header is chosen by the client, so it alone cannot prove the caller is
// on this computer (e.g. with APP_HOST=0.0.0.0). Behind Docker's proxy the
// peer is another container, so the dashboard asks for the token instead.
func loopbackRemote(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func loopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(strings.ToLower(host), "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// sameOriginRequest rejects requests a browser marks as cross-site, and any
// Origin that is not a loopback address.
func sameOriginRequest(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" {
		rest, ok := strings.CutPrefix(o, "http://")
		if !ok {
			return false
		}
		return loopbackHost(rest)
	}
	return true
}
