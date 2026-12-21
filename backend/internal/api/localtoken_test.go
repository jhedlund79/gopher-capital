package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLocalToken(t *testing.T) {
	h := NewHandler(Options{Store: fakeStore{version: 1}, APIToken: "secret", LocalToken: true})
	remote := "127.0.0.1:50123"
	req := func(host string, hdr map[string]string) (int, string) {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/auth/local-token", nil)
		r.Host = host
		r.RemoteAddr = remote
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, r)
		var body struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &body)
		return rr.Code, body.Token
	}
	ok := map[string]string{LocalTokenHeader: "1", "Sec-Fetch-Site": "same-origin", "Origin": "http://127.0.0.1:5173"}
	for _, host := range []string{"127.0.0.1:8080", "localhost:5173", "[::1]:8080"} {
		if code, tok := req(host, ok); code != 200 || tok != "secret" {
			t.Fatalf("%s: %d %q", host, code, tok)
		}
	}
	cases := map[string]struct {
		host string
		hdr  map[string]string
	}{
		"no header":          {"127.0.0.1:8080", map[string]string{"Sec-Fetch-Site": "same-origin"}},
		"dns rebinding":      {"evil.example:8080", ok},
		"lan address":        {"192.168.1.20:8080", ok},
		"cross-site fetch":   {"127.0.0.1:8080", map[string]string{LocalTokenHeader: "1", "Sec-Fetch-Site": "cross-site"}},
		"foreign origin":     {"127.0.0.1:8080", map[string]string{LocalTokenHeader: "1", "Origin": "https://evil.example"}},
		"https origin trick": {"127.0.0.1:8080", map[string]string{LocalTokenHeader: "1", "Origin": "http://localhost.evil.example"}},
	}
	for name, c := range cases {
		if code, tok := req(c.host, c.hdr); code != http.StatusForbidden || tok != "" {
			t.Errorf("%s: want 403, got %d %q", name, code, tok)
		}
	}
	// A forged Host header from another machine on the network.
	remote = "192.168.1.50:41000"
	if code, tok := req("localhost:8080", map[string]string{LocalTokenHeader: "1"}); code != http.StatusForbidden || tok != "" {
		t.Fatalf("forged Host from the LAN: %d %q", code, tok)
	}
	off := NewHandler(Options{Store: fakeStore{version: 1}, APIToken: "secret"})
	r := httptest.NewRequest(http.MethodGet, "/api/v1/auth/local-token", nil)
	r.Host = "127.0.0.1:8080"
	r.Header.Set(LocalTokenHeader, "1")
	rr := httptest.NewRecorder()
	off.ServeHTTP(rr, r)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("disabled: %d", rr.Code)
	}
}
