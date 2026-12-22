package storage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/rsu"
)

type closes struct{ price float64 }

func (c closes) AdjustedDaily(_ context.Context, syms []string, _, to time.Time) (map[string][]market.Bar, market.Feed, string, error) {
	return map[string][]market.Bar{syms[0]: {{Symbol: syms[0], Timeframe: "1Day", Start: to.AddDate(0, 0, -1), Close: c.price}}}, market.FeedSIP, "", nil
}

func TestDeletedImportedSaleStaysDeleted(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := rsu.New(db.RSU(), nil, func() time.Time { return time.Date(2026, 12, 21, 17, 0, 0, 0, time.UTC) }, nil)
	sales := []byte("Date Acquired,Date Sold,Quantity,Total Proceeds\n2026-01-15,2026-06-01,10,3000\n")
	for _, f := range [][]byte{[]byte("Vest Date,Quantity,Price,Shares Withheld\n2026-01-15,100,300,40\n"), sales} {
		if p, err := s.Import(ctx, f, true); err != nil || p.Adds != 1 {
			t.Fatalf("%+v %v", p, err)
		}
	}
	v, err := s.View(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSale(ctx, v.Lots[0].Sales[0].ID); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Import(ctx, sales, true); err != nil || p.Adds != 0 || p.Skips != 1 {
		t.Fatalf("came back: %+v %v", p, err)
	}
	if err := s.DeleteVest(ctx, v.Lots[0].ID); err != nil {
		t.Fatal(err)
	}
	if d, err := db.RSU().DeletedSales(ctx); err != nil || len(d) != 0 {
		t.Fatalf("%v %v", d, err)
	}
}

func TestRSUTrackerRoundTrip(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := func() time.Time { return time.Date(2026, 12, 21, 17, 0, 0, 0, time.UTC) }
	s := rsu.New(db.RSU(), closes{400}, now, nil)
	view := func() rsu.View {
		t.Helper()
		v, err := s.View(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := view(); v.Settings.Symbol != "AXP" || len(v.Lots) != 0 {
		t.Fatalf("empty tracker: %+v", v)
	}
	file := []byte("Vest Date,Quantity,Price,Net Share Proceeds,Order Number\n2026-01-15,100,300,60,A1\n2026-01-15,100,300,60,A2\n")
	if p, err := s.Import(ctx, file, false); err != nil || p.Adds != 2 || p.Applied || len(view().Lots) != 0 {
		t.Fatalf("preview: %+v %v", p, err)
	}
	for i, adds := range []int{2, 0} {
		if p, err := s.Import(ctx, file, true); err != nil || p.Adds != adds || len(view().Lots) != 2 {
			t.Fatalf("import %d: %+v %v", i, p, err)
		}
	}
	s.Tick(ctx)
	other := money.Cents(4_800_000)
	if err := s.SetSettings(ctx, rsu.Settings{Symbol: "axp", OtherSavings: &other}); err != nil {
		t.Fatal(err)
	}
	v := view()
	if v.Totals.Value != 4_800_000 || v.Totals.Share == nil || *v.Totals.Share != 0.5 || v.Quote.Date != "2026-12-20" {
		t.Fatalf("totals %+v quote %+v", v.Totals, v.Quote)
	}
	id := v.Lots[0].ID
	var in rsu.InputError
	sale := rsu.Sale{VestID: id, Date: "2026-12-01", Shares: money.WholeShares(61), Proceeds: 1}
	if err := s.AddSale(ctx, sale); !errors.As(err, &in) {
		t.Fatalf("sold more than kept: %v", err)
	}
	sale.Shares = money.WholeShares(60)
	if err := s.AddSale(ctx, sale); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSettings(ctx, rsu.Settings{Symbol: "MSFT"}); !errors.As(err, &in) {
		t.Fatalf("changed the stock under existing vests: %v", err)
	}
	if err := s.SaveVest(ctx, rsu.Vest{ID: id, Date: "2026-01-15", Shares: money.WholeShares(50)}); !errors.As(err, &in) {
		t.Fatalf("shrank a vest below its sales: %v", err)
	}
	if err := s.DeleteVest(ctx, id); err != nil {
		t.Fatal(err)
	}
	if sales, err := db.RSU().Sales(ctx); err != nil || len(sales) != 0 {
		t.Fatalf("sales left behind: %v %v", sales, err)
	}
	if err := s.DeleteVest(ctx, id); !errors.Is(err, rsu.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestVestSharesDate(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := db.RSU()
	v := rsu.Vest{Date: "2027-01-15", Shares: money.WholeShares(10), Source: "manual"}
	save := func(month time.Month) string {
		t.Helper()
		if err := st.SaveBatch(ctx, []rsu.Vest{v}, nil, time.Date(2026, month, 5, 17, 0, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
		all, err := st.Vests(ctx)
		if err != nil || len(all) != 1 {
			t.Fatalf("%+v %v", all, err)
		}
		v = all[0]
		return v.Saved
	}
	if got := save(1); got != "2026-01-05" {
		t.Error(got)
	}
	if v.Grant = "G"; save(2) != "2026-01-05" {
		t.Error("another name moved the date of the shares")
	}
	if v.Shares = money.WholeShares(20); save(3) != "2026-03-05" {
		t.Error("new shares kept the old date")
	}
}
