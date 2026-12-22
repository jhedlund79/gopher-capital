package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/invest"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
)

// recentPrices knows only the benchmark and AAA, at $10 every weekday.
type recentPrices struct{}

func (recentPrices) AdjustedDailyClosed(_ context.Context, symbols []string, from, to time.Time) (map[string][]market.Bar, market.Feed, string, error) {
	out := map[string][]market.Bar{}
	for _, s := range symbols {
		for d := from; (s == "AAA" || s == invest.Benchmark) && d.Before(to); d = d.AddDate(0, 0, 1) {
			if d.Weekday()%6 != 0 {
				out[s] = append(out[s], market.Bar{Symbol: s, Start: d, Close: 10})
			}
		}
	}
	return out, "", "", nil
}

func TestPortfolioEndpoints(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc, err := invest.New(ctx, invest.Options{Data: recentPrices{}, Store: db.Invest()})
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(Options{Store: fakeStore{}, APIToken: "tok", Invest: svc})
	do := func(method, path, body string, want int) (v invest.View) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/portfolios"+path, strings.NewReader(body))
		if want != http.StatusUnauthorized {
			req.Header.Set("Authorization", "Bearer tok")
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, rr.Code, rr.Body, want)
		}
		_ = json.Unmarshal(rr.Body.Bytes(), &v)
		return v
	}
	if v := do("GET", "", "", 200); !v.Available || len(v.Mixes) == 0 || v.Portfolios == nil {
		t.Fatalf("empty view %+v", v)
	}
	body := `{"name":"Mine","capital_cents":100000,"holdings":[{"symbol":"aaa","weight_bps":5000}],"rebalance":"yearly"}`
	do("POST", "", body, http.StatusUnauthorized)
	do("POST", "", strings.Replace(body, "aaa", "zzz", 1), http.StatusBadRequest)
	id := fmt.Sprintf("/%d", do("POST", "", body, 200).Portfolios[0].ID)
	do("POST", "", body, http.StatusBadRequest) // the name is taken
	do("POST", id+"/orders", `{"symbol":"AAA","side":"buy","amount_cents":60000}`, http.StatusBadRequest)
	if v := do("POST", id+"/orders", `{"symbol":"AAA","side":"buy","amount_cents":50000}`, 200); len(v.Portfolios[0].Orders) != 2 {
		t.Fatalf("orders %+v", v.Portfolios[0].Orders)
	}
	do("DELETE", id+"/orders/2", "", 200)
	do("DELETE", id+"/orders/2", "", http.StatusNotFound)
	do("POST", "/simulate", `{"holdings":[{"symbol":"AAA","weight_bps":10000}],"years":1}`, 200)
	do("POST", "/simulate", `{"holdings":[],"years":1}`, http.StatusBadRequest)

	// Saved across a restart.
	again, err := invest.New(ctx, invest.Options{Store: db.Invest()})
	if err != nil || len(again.View().Portfolios) != 1 || again.View().Portfolios[0].Orders[0].Symbol != "AAA" {
		t.Fatalf("reloaded %+v %v", again.View(), err)
	}
	do("DELETE", id, "", 200)
	do("DELETE", "/x", "", http.StatusBadRequest)
	if v := do("GET", "", "", 200); len(v.Portfolios) != 0 {
		t.Fatal("not deleted")
	}
}
