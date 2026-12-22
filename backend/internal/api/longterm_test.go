package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jhedlund79/gopher-capital/backend/internal/longterm"
)

func TestLongtermEndpoints(t *testing.T) {
	lt := longterm.New(context.Background(), longterm.Options{})
	h := NewHandler(Options{Store: fakeStore{}, APIToken: "tok", Longterm: lt})
	do := func(method, path, body string, auth bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if auth {
			req.Header.Set("Authorization", "Bearer tok")
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}
	rr := do(http.MethodGet, "/api/v1/longterm", "", false)
	var v longterm.View
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &v) != nil || v.Available || v.Config.TopN != 10 {
		t.Fatalf("GET: %d %s", rr.Code, rr.Body)
	}
	if rr := do(http.MethodPost, "/api/v1/longterm/refresh", "", false); rr.Code != http.StatusUnauthorized {
		t.Fatalf("refresh without token: %d", rr.Code)
	}
	if rr := do(http.MethodPost, "/api/v1/longterm/refresh", "", true); rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("refresh without Alpaca: %d", rr.Code)
	}
	if rr := do(http.MethodPost, "/api/v1/longterm/portfolio/start", "", false); rr.Code != http.StatusUnauthorized {
		t.Fatalf("portfolio without token: %d", rr.Code)
	}
	if rr := do(http.MethodPost, "/api/v1/longterm/portfolio/start", "", true); rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("portfolio without Alpaca: %d", rr.Code)
	}
	if rr := do(http.MethodPost, "/api/v1/longterm/portfolio/stop", "", true); rr.Code != http.StatusConflict {
		t.Fatalf("stop without a portfolio: %d", rr.Code)
	}
	c := longterm.Defaults()
	c.TopN = 5
	b, _ := json.Marshal(c)
	if rr := do(http.MethodPut, "/api/v1/longterm/config", string(b), true); rr.Code != 200 || lt.View().Config.TopN != 5 {
		t.Fatalf("config: %d %s", rr.Code, rr.Body)
	}
	c.TopN = 0
	b, _ = json.Marshal(c)
	if rr := do(http.MethodPut, "/api/v1/longterm/config", string(b), true); rr.Code != 400 {
		t.Fatalf("bad config: %d", rr.Code)
	}
}
