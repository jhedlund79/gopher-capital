package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jhedlund79/microtrader-ai/backend/internal/daily"
	"github.com/jhedlund79/microtrader-ai/backend/internal/rsu"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
)

func TestDailyAndRSUEndpoints(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := NewHandler(Options{Store: fakeStore{}, APIToken: "tok", Daily: daily.New(ctx, daily.Options{Store: db.Daily()}), RSU: rsu.New(db.RSU(), nil, nil, nil)})
	host, peer := "localhost:8080", "127.0.0.1:5000"
	do := func(method, path, body string, auth bool, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host, req.RemoteAddr = host, peer
		if auth {
			req.Header.Set("Authorization", "Bearer tok")
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, rr.Code, rr.Body, want)
		}
		return rr.Body.Bytes()
	}
	var dv daily.View
	if err := json.Unmarshal(do("GET", "/api/v1/daily", "", false, 200), &dv); err != nil || dv.Available || len(dv.Rules) != 4 {
		t.Fatalf("daily view %+v %v", dv, err)
	}
	do("POST", "/api/v1/daily/backtest", "", false, http.StatusUnauthorized)
	do("POST", "/api/v1/daily/backtest", "", true, http.StatusServiceUnavailable)
	do("POST", "/api/v1/daily/paper/start", `{"rule":"rotation"}`, true, http.StatusServiceUnavailable)
	do("POST", "/api/v1/daily/paper/stop", "", true, http.StatusConflict)

	host = "rebound.example"
	do("GET", "/api/v1/rsu", "", false, http.StatusUnauthorized)
	host, peer = "localhost:8080", "192.168.1.20:5000"
	do("GET", "/api/v1/rsu", "", false, http.StatusUnauthorized)
	do("GET", "/api/v1/rsu", "", true, 200)
	peer = "127.0.0.1:5000"
	do("GET", "/api/v1/rsu", "", false, 200)
	do("POST", "/api/v1/rsu/vests", `{"date":"2026-01-15","shares":10}`, false, http.StatusUnauthorized)
	do("POST", "/api/v1/rsu/vests", `{"date":"15/01/2026","shares":10}`, true, http.StatusBadRequest)
	var v rsu.View
	b := do("POST", "/api/v1/rsu/vests", `{"date":"2026-01-15","shares":10.5,"withheld":4,"price":312.4375,"grant":"G"}`, true, 200)
	if err := json.Unmarshal(b, &v); err != nil || len(v.Lots) != 1 || !bytes.Contains(b, []byte(`"price":312.4375`)) {
		t.Fatalf("vest: %s", b)
	}
	do("POST", "/api/v1/rsu/sales", `{"vest_id":1,"date":"2026-02-01","shares":2,"proceeds_cents":60000}`, true, 200)
	do("POST", "/api/v1/rsu/sales", `{"vest_id":9,"date":"2026-02-01","shares":2,"proceeds_cents":60000}`, true, http.StatusNotFound)
	do("PUT", "/api/v1/rsu/settings", `{"symbol":"AXP","other_savings_cents":null}`, true, 200)
	file := base64.StdEncoding.EncodeToString([]byte("Vest Date,Quantity\n2026-02-15,5\n"))
	var p rsu.Plan
	if err := json.Unmarshal(do("POST", "/api/v1/rsu/import", `{"content":"`+file+`","apply":true}`, true, 200), &p); err != nil || !p.Applied || p.Adds != 1 {
		t.Fatalf("import %+v %v", p, err)
	}
	do("POST", "/api/v1/rsu/import", `{"content":"JVBERg=="}`, true, http.StatusBadRequest)
	do("DELETE", "/api/v1/rsu/vests/1", "", true, 200)
	do("DELETE", "/api/v1/rsu/vests/1", "", true, http.StatusNotFound)
}
