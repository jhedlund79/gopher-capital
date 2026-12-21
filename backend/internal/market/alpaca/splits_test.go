package alpaca

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestSplitsParsesAndPaginates(t *testing.T) {
	c, fake := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/corporate-actions" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Get("types") != "forward_split,reverse_split" || q.Get("start") != "2026-12-01" || q.Get("end") != "2026-12-31" {
			t.Errorf("query %v", q)
		}
		if q.Get("page_token") == "" {
			w.Write([]byte(`{"corporate_actions":{"forward_splits":[{"symbol":"nvda","new_rate":10,"old_rate":1,"ex_date":"2026-12-10","process_date":"2026-12-10"}],
				"reverse_splits":[{"symbol":"XYZ","new_rate":1,"old_rate":20,"ex_date":"2026-12-03"},{"symbol":"NOD","new_rate":1,"old_rate":5}]},"next_page_token":"p2"}`))
			return
		}
		w.Write([]byte(`{"corporate_actions":{"forward_splits":[{"symbol":"AAPL","new_rate":4,"old_rate":1,"ex_date":"2026-12-20"}]},"next_page_token":null}`))
	})
	got, err := c.Splits(context.Background(), []string{"NVDA", "XYZ", "AAPL", "NOD"},
		time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Symbol != "XYZ" || !got[0].Reverse || got[1].Symbol != "NVDA" || got[1].Ratio() != 10 || got[2].Symbol != "AAPL" {
		t.Fatalf("%+v", got)
	}
	if got[0].Ratio() != 0.05 {
		t.Fatalf("reverse ratio %v", got[0].Ratio())
	}
	if len(fake.requests) != 2 {
		t.Fatalf("requests %d", len(fake.requests))
	}
}
