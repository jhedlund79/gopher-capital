package screener

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

type fakeSrc struct {
	actives   []market.Active
	movers    market.Movers
	closes    map[string]float64
	assets    map[string]market.Asset
	assetHits int
}

func (f *fakeSrc) MostActives(context.Context, string, int) ([]market.Active, time.Time, error) {
	return f.actives, time.Date(2026, 12, 18, 21, 0, 0, 0, time.UTC), nil
}
func (f *fakeSrc) Movers(context.Context, int) (market.Movers, error) { return f.movers, nil }
func (f *fakeSrc) Asset(_ context.Context, s string) (market.Asset, error) {
	f.assetHits++
	a, ok := f.assets[s]
	if !ok {
		return a, errors.New("not found")
	}
	return a, nil
}
func (f *fakeSrc) Bars(_ context.Context, r market.BarsRequest) (map[string][]market.Bar, error) {
	out := map[string][]market.Bar{}
	for _, s := range r.Symbols {
		if c, ok := f.closes[s]; ok {
			out[s] = []market.Bar{{Symbol: s, Close: c}}
		}
	}
	return out, nil
}

func eq(sym string) market.Asset {
	return market.Asset{Symbol: sym, Class: "us_equity", Exchange: "NASDAQ", Status: "active", Tradable: true}
}

func TestRunRanksFiltersAndExplains(t *testing.T) {
	src := &fakeSrc{
		actives: []market.Active{{Symbol: "NVDA", Volume: 180e6}, {Symbol: "SPY", Volume: 90e6}, {Symbol: "SNDL", Volume: 80e6},
			{Symbol: "PLTR", Volume: 60e6}, {Symbol: "OTCX", Volume: 50e6}, {Symbol: "BAD", Volume: 40e6}, {Symbol: "ABC1", Volume: 1}},
		movers: market.Movers{Gainers: []market.Mover{{Symbol: "PLTR", PercentChange: 8, Price: 78}, {Symbol: "MOON", PercentChange: 140, Price: 12},
			{Symbol: "AMD", PercentChange: 5, Price: 140}}},
		closes: map[string]float64{"NVDA": 180, "SNDL": 1.8, "OTCX": 9, "BAD": 20},
		assets: map[string]market.Asset{"NVDA": eq("NVDA"), "PLTR": eq("PLTR"), "AMD": eq("AMD"), "SNDL": eq("SNDL"),
			"OTCX": {Symbol: "OTCX", Class: "us_equity", Exchange: "OTC", Status: "active", Tradable: true}},
	}
	cfg := Defaults()
	cfg.Exclude = []string{"AMD"}
	now := time.Date(2026, 12, 21, 14, 20, 0, 0, time.UTC) // 9:20 ET
	s := New(src)
	r := s.Run(context.Background(), cfg, []string{"SPY"}, "premarket", now)
	if r.Date != "2026-12-21" || len(r.Errors) != 0 {
		t.Fatalf("result = %+v", r)
	}
	if got := strings.Join(r.Symbols(), ","); got != "PLTR,NVDA" {
		t.Fatalf("picks = %s (rejected %+v)", got, r.Rejected)
	}
	if r.Picks[0].Rank != 1 || len(r.Picks[0].Reasons) != 2 || r.Picks[0].PercentChange == nil {
		t.Errorf("PLTR pick = %+v", r.Picks[0])
	}
	why := map[string]string{}
	for _, x := range r.Rejected {
		why[x.Symbol] = x.Reason
	}
	for sym, want := range map[string]string{"MOON": "limit", "AMD": "exclude", "SNDL": "below", "OTCX": "listed exchange", "BAD": "lookup", "ABC1": "common-stock"} {
		if !strings.Contains(why[sym], want) {
			t.Errorf("%s rejection = %q, want %q", sym, why[sym], want)
		}
	}
	if _, ok := why["SPY"]; ok {
		t.Error("watched symbols should be skipped silently")
	}
	hits := src.assetHits
	s.Run(context.Background(), cfg, nil, "open", now.Add(time.Hour))
	if src.assetHits != hits { // SPY has no price; the rest are cached
		t.Errorf("asset cache not used: %d -> %d", hits, src.assetHits)
	}

	cfg.MaxPicks = 1
	if r := s.Run(context.Background(), cfg, nil, "manual", now); len(r.Picks) != 1 {
		t.Errorf("max picks not applied: %v", r.Symbols())
	}
}

func TestValidateAndUnion(t *testing.T) {
	c := Defaults()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.MaxPicks, c.Sources, c.Exclude, c.MaxPrice = 99, []string{"x"}, []string{"bad ticker"}, 1
	err := c.Validate()
	for _, want := range []string{"max picks", "unknown source", "valid ticker", "max price"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
	n := Config{Exclude: []string{" amd", "AMD", ""}}
	n.Normalize()
	if !slices.Equal(n.Exclude, []string{"AMD"}) {
		t.Errorf("normalize = %v", n.Exclude)
	}
	if got := Union([]string{"A", "B"}, []string{"B", "C"}, nil); !slices.Equal(got, []string{"A", "B", "C"}) {
		t.Errorf("union = %v", got)
	}
}
