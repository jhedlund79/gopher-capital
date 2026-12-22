package rsu

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

func sh(f float64) money.Shares { return microShares(f) }

func TestValueRoundsToNearestCent(t *testing.T) {
	for _, c := range []struct {
		p    float64
		q    float64
		want money.Cents
	}{{312.4375, 10, 312438}, {312.4374, 10, 312437}, {0.005, 1, 1}, {999_999, 9_999_999, 999998900000100}, {0, 5, 0}} {
		if got := value(PriceFromFloat(c.p), sh(c.q)); got != c.want {
			t.Errorf("%v × %v = %d, want %d", c.p, c.q, got, c.want)
		}
	}
}

func TestGrantNameLengthIsInCharacters(t *testing.T) {
	v := Vest{Date: "2026-01-15", Shares: sh(1), Grant: strings.Repeat("é", 80)}
	if err := v.Validate(); err != nil {
		t.Error(err)
	}
}

func TestLongTermStartsTheDayAfterOneYear(t *testing.T) {
	for vest, want := range map[string]string{"2025-03-01": "2026-03-02", "2023-02-28": "2024-03-01", "2024-02-28": "2025-03-01", "2024-02-29": "2025-03-01", "2025-12-31": "2027-01-01"} {
		d, _ := checkDate(vest)
		if got := longTermOn(d).Format("2006-01-02"); got != want {
			t.Errorf("vest %s: long-term from %s, want %s", vest, got, want)
		}
	}
}

func TestComputeLotsAndTotals(t *testing.T) {
	other := money.Cents(3_000_000)
	set := Settings{Symbol: "AXP", OtherSavings: &other}
	q := Quote{Price: PriceFromFloat(400), Date: "2026-12-18"}
	vests := []Vest{
		{ID: 1, Date: "2025-01-15", Shares: sh(100), Withheld: sh(40), Price: PriceFromFloat(300)},
		{ID: 2, Date: "2026-01-15", Shares: sh(50), Withheld: sh(20), Price: PriceFromFloat(420)},
		{ID: 3, Date: "2026-07-15", Shares: sh(10)}, // price not known
		{ID: 4, Date: "2027-01-15", Shares: sh(80)},
	}
	sales := []Sale{{VestID: 1, Date: "2026-01-15", Shares: sh(10), Proceeds: 350_000}, {VestID: 1, Date: "2026-01-16", Shares: sh(10), Proceeds: 350_000}}
	v, err := Compute(set, q, vests, sales, "2026-12-21")
	if err != nil {
		t.Fatal(err)
	}
	a := v.Lots[3]
	if a.ID != 1 || a.Held != sh(40) || a.Basis != 1_200_000 || *a.Gain != 400_000 || !a.LongTerm || a.Income != 3_000_000 {
		t.Fatalf("lot 1: %+v", a)
	}
	if a.Sales[0].LongTerm || !a.Sales[1].LongTerm || *a.Sales[0].Gain != 50_000 {
		t.Fatalf("sales around the one-year mark: %+v", a.Sales)
	}
	b := v.Lots[2]
	if b.LongTerm || b.LongTermOn != "2027-01-16" || b.DaysToLong != 26 || *b.Gain != -60_000 {
		t.Fatalf("lot 2: %+v", b)
	}
	if c := v.Lots[1]; !c.NeedsPrice || c.Gain != nil || c.Value != 400_000 {
		t.Fatalf("lot 3: %+v", c)
	}
	tt := v.Totals
	if tt.Held != sh(80) || tt.Value != 3_200_000 || tt.LongTermGain != 400_000 || tt.ShortTermGain != -60_000 || tt.MissingPrice != 1 || tt.MissingWithheld != 3 ||
		tt.UpcomingShares != sh(80) || tt.UpcomingValue != 3_200_000 || tt.NextVest != "2027-01-15" {
		t.Fatalf("totals: %+v", tt)
	}
	if want := 3_200_000.0 / 6_200_000; tt.Share == nil || *tt.Share != want {
		t.Fatalf("share of savings %v, want %v", tt.Share, want)
	}
	set.OtherSavings = nil
	if v, _ := Compute(set, q, vests, sales, "2026-12-21"); v.Totals.Share != nil {
		t.Fatal("share of savings without the other savings")
	}
}

const releases = "\uFEFFVest Date,Order Number,Plan,Type,Status,Price,Quantity,Net Cash Proceeds,Net Share Proceeds,Tax Payment Method\n" +
	"15-Jan-2026,ORD1,2024 Award,Release,Complete,\"$312.4375\",\"1,050.000\",$0.00,630.000,Withhold to Cover\n" +
	"15-Jan-2026,ORD2,2025 Award,Release,Complete,$312.4375,20,$0.00,12,Withhold to Cover\n" +
	"15-Feb-2026,ORD3,2025 Award,Sale,Complete,$312.4375,20,$0.00,12,\n" +
	"15-Mar-2026,ORD4,2025 Award,Release,Cancelled,$312.4375,20,$0.00,12,\n" +
	"\"Please note that this report is for information only.\",,,,,,,,,\n"

func TestParseReleasesReport(t *testing.T) {
	p, err := parse([]byte(releases), "AXP")
	if err != nil {
		t.Fatal(err)
	}
	if p.sales || len(p.rows) != 2 || len(p.skipped) != 2 {
		t.Fatalf("parsed %+v", p)
	}
	v := p.rows[0].vest
	if v.Date != "2026-01-15" || v.Shares != sh(1050) || v.Withheld != sh(420) || v.Price != 312_437_500 || v.Grant != "2024 Award" {
		t.Fatalf("vest %+v", v)
	}
	if p.rows[0].line != 2 || p.skipped[0].Line != 4 {
		t.Fatalf("line numbers: %d, %+v", p.rows[0].line, p.skipped)
	}
}

const gains = "Account summary for tax year 2026\n\nRecord Type,Symbol,Plan Type,Quantity,Date Acquired,Adjusted Cost Basis,Date Sold,Total Proceeds,Vest Date,Grant Number\n" +
	"Summary,AXP,,30,,,,\"$10,000.00\",,\n" +
	"Sell,AXP,RS,10,01/15/2026,3000,03/02/2026,\"$3,300.10\",01/15/2026,G1\n" +
	"Sell,AXP,ESPP,10,01/15/2026,3000,03/02/2026,\"$3,300.10\",,\n" +
	"Sell,MSFT,RS,10,01/15/2026,3000,03/02/2026,\"$3,300.10\",01/15/2026,G1\n" +
	"Sell,AXP,RS,10,01/15/2020,3000,03/02/2026,\"$3,300.10\",01/15/2020,G1\n"

func TestPlanIsIdempotentAndMatchesManualEntries(t *testing.T) {
	p, err := parse([]byte(releases), "AXP")
	if err != nil {
		t.Fatal(err)
	}
	manual := Vest{ID: 7, Date: "2026-01-15", Shares: sh(20), Withheld: sh(8), Source: "manual", Grant: "My 2025 grant"}
	pl := plan(p, []Vest{manual}, nil)
	if pl.Adds != 1 || pl.Updates != 1 || pl.Skips != 2 {
		t.Fatalf("plan %+v", pl)
	}
	if u := pl.Changes[1].Vest; u.ID != 7 || u.Price != 312_437_500 || u.Grant != "My 2025 grant" {
		t.Fatalf("update %+v", u)
	}
	stored := []Vest{*pl.Changes[0].Vest, *pl.Changes[1].Vest}
	stored[0].ID = 8
	if again := plan(p, stored, nil); again.Same != 2 || again.Adds+again.Updates != 0 {
		t.Fatalf("second import: %+v", again)
	}

	g, err := parse([]byte(gains), "AXP")
	if err != nil {
		t.Fatal(err)
	}
	sp := plan(g, stored, nil)
	if sp.Kind != "sales" || sp.Adds != 1 || sp.Skips != 3 {
		t.Fatalf("sales plan %+v", sp)
	}
	s := *sp.Changes[0].Sale
	if s.Proceeds != 330_010 || s.Date != "2026-03-02" || s.VestID == 0 {
		t.Fatalf("sale %+v", s)
	}
	if again := plan(g, stored, []Sale{s}); again.Same != 1 || again.Adds != 0 {
		t.Fatalf("second sales import %+v", again)
	}
}

func planOf(t *testing.T, file string, vests []Vest, sales []Sale) Plan {
	t.Helper()
	p, err := parse([]byte(file), "AXP")
	if err != nil {
		t.Fatal(err)
	}
	return plan(p, vests, sales)
}

func TestImportRecognisesTheSameVestInAnotherReport(t *testing.T) {
	schedule := "Vest Date,Quantity,Grant Number\n01/15/2026,20,G1\n01/15/2026,20,G2\n"
	first := planOf(t, schedule, nil, nil)
	stored := []Vest{*first.Changes[0].Vest, *first.Changes[1].Vest}
	stored[0].ID, stored[1].ID = 1, 2
	report := "Vest Date,Order Number,Plan,Quantity,Price\n01/15/2026,ORD1,G2,20,300\n01/15/2026,ORD2,G1,20,300\n01/15/2026,ORD3,G3,20,300\n"
	pl := planOf(t, report, stored, nil)
	if pl.Adds != 1 || pl.Updates != 2 || pl.Changes[0].Vest.ID != 2 || pl.Changes[1].Vest.ID != 1 || pl.Changes[2].Reason == "" {
		t.Fatalf("%+v", pl)
	}
	stored = []Vest{*pl.Changes[1].Vest, *pl.Changes[0].Vest, *pl.Changes[2].Vest}
	stored[2].ID = 3
	for _, f := range []string{report, schedule} {
		if again := planOf(t, f, stored, nil); again.Adds+again.Updates != 0 {
			t.Fatalf("not recognised again: %+v", again)
		}
	}
	// Another grant that vests the same day is not the same vest.
	if pl := planOf(t, "Vest Date,Quantity,Grant Number\n01/15/2026,20,G9\n", []Vest{*first.Changes[0].Vest}, nil); pl.Adds != 1 || pl.Changes[0].Reason == "" {
		t.Fatalf("other grant: %+v", pl)
	}
}

func TestImportKeepsCorrectionsMadeByHand(t *testing.T) {
	first := planOf(t, "Vest Date,Order Number,Quantity,Price\n01/15/2026,1,20,312.44\n", nil, nil)
	v := *first.Changes[0].Vest
	v.ID, v.Source, v.Price = 1, "manual", PriceFromFloat(310.10)
	pl := planOf(t, "Vest Date,Order Number,Quantity,Price,Shares Withheld\n01/15/2026,1,20,312.44,8\n", []Vest{v}, nil)
	if got := pl.Changes[0]; got.Action != "update" || got.Vest.Price != v.Price || got.Vest.Withheld != sh(8) || got.Reason == "" {
		t.Fatalf("%+v", got)
	}
	if got := planOf(t, "Vest Date,Order Number,Quantity,Price\n01/15/2026,1,20,312.44\n", []Vest{v}, nil).Changes[0]; got.Action != "same" || got.Reason == "" {
		t.Fatalf("%+v", got)
	}
}

func TestImportAndTheWithheldCount(t *testing.T) {
	const file = "Vest Date,Order Number,Price,Quantity,Net Share Proceeds\n01/15/2026,1,300,20,"
	v := *planOf(t, file+"0\n", nil, nil).Changes[0].Vest // before the release
	if v.ID = 1; v.Withheld != 0 {
		t.Fatalf("not known yet: %+v", v)
	}
	v = *planOf(t, file+"12\n", []Vest{v}, nil).Changes[0].Vest
	if v.Withheld != sh(8) {
		t.Fatalf("%+v", v)
	}
	if got := planOf(t, file+"20\n", []Vest{v}, nil).Changes[0].Vest; got.Withheld != 0 {
		t.Fatalf("taxes paid in cash: %+v", got)
	}
	typed := Vest{ID: 2, Date: "2026-01-15", Shares: sh(20), Source: "manual"} // ahead of time
	typed = *planOf(t, file+"0\n", []Vest{typed}, nil).Changes[0].Vest
	if got := planOf(t, file+"12\n", []Vest{typed}, nil).Changes[0].Vest; got.Withheld != sh(8) {
		t.Fatalf("typed before the release: %+v", got)
	}
	v.Source, v.Withheld = "manual", 0 // corrected by hand
	if got := planOf(t, file+"12\n", []Vest{v}, nil).Changes[0]; got.Action != "same" || got.Reason == "" {
		t.Fatalf("%+v", got)
	}
}

func TestNumbersWithCommas(t *testing.T) {
	for in, want := range map[string]float64{"$1,234.56": 1234.56, "1,050.000": 1050, "(1,000)": -1000, "12": 12} {
		if got, err := parseNumber(in); err != nil || got != want {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
	for _, in := range []string{"12,5", "312,44", "1,23,456", "1.234,56"} {
		if got, err := parseNumber(in); err == nil {
			t.Errorf("%s read as %v", in, got)
		}
	}
	if _, err := parse([]byte("Vest Date;Quantity;Price\n2026-01-15;12;312,440\n"), "AXP"); err == nil || !strings.Contains(err.Error(), "comma") {
		t.Errorf("semicolon file: %v", err)
	}
	p, err := parse([]byte("Tax year 2026, all grants\n\nVest Date\tGrant\tQuantity\tPrice\n01/15/2026\t\t20\t312\n"), "AXP")
	if err != nil || p.rows[0].vest.Shares != sh(20) || p.rows[0].vest.Price != PriceFromFloat(312) {
		t.Errorf("empty cell in a tab-separated file: %+v %v", p, err)
	}
}

func TestSplitNote(t *testing.T) {
	split := []market.Split{{Symbol: "AXP", ExDate: "2026-06-01", OldRate: 1, NewRate: 2}}
	before, after := Lot{Vest: Vest{Date: "2026-01-15"}, Held: sh(1)}, Lot{Vest: Vest{Date: "2026-08-15"}, Held: sh(1)}
	if n := splitNote(split, "AXP", []Lot{before}, "2026-12-21"); !strings.Contains(n, "became 2") {
		t.Errorf("no warning: %q", n)
	}
	if n := splitNote(split, "AXP", []Lot{after}, "2026-12-21") + splitNote(split, "AXP", []Lot{before}, "2026-05-31"); n != "" {
		t.Errorf("needless warning: %q", n)
	}
	coming := Lot{Vest: Vest{Date: "2027-01-15", Saved: "2026-01-02"}, Upcoming: true}
	if n := splitNote(split, "AXP", []Lot{coming}, "2026-12-21"); n == "" {
		t.Error("no warning for a coming vest entered before the split")
	}
	coming.Saved = "2026-06-02"
	if n := splitNote(split, "AXP", []Lot{coming}, "2026-12-21"); n != "" {
		t.Errorf("entered after the split: %q", n)
	}
}

func TestSalesMatchEachStoredSaleOnce(t *testing.T) {
	vests := []Vest{{ID: 1, Date: "2026-01-15", Shares: sh(50), Grant: "G1", WithheldKnown: true}, {ID: 2, Date: "2026-01-15", Shares: sh(50), Grant: "G2", WithheldKnown: true}}
	const head = "Date Acquired,Date Sold,Quantity,Total Proceeds,Grant Number\n"
	manual := []Sale{{ID: 5, VestID: 2, Date: "2026-03-02", Shares: sh(10), Proceeds: 310_000, Source: "manual"}}
	// The second line is the one typed in, on the other vest; the first is new.
	pl := planOf(t, head+"01/15/2026,03/02/2026,10,3050,G2\n01/15/2026,03/02/2026,10,3100,G2\n", vests, manual)
	if pl.Adds != 1 || pl.Same != 1 || pl.Changes[0].Action != "add" || pl.Changes[0].Sale.VestID != 2 {
		t.Fatalf("%+v", pl)
	}
	// Typed in before fees.
	if pl := planOf(t, head+"01/15/2026,03/02/2026,10,3099.50,G1\n", vests, manual); pl.Same != 1 {
		t.Fatalf("%+v", pl)
	}
}

func TestOneOrderForSeveralLots(t *testing.T) {
	const head = "Vest Date,Order Number,Quantity\n"
	pl := planOf(t, head+"01/15/2026,7,10\n01/15/2026,7,20\n", nil, nil)
	stored := []Vest{*pl.Changes[0].Vest, *pl.Changes[1].Vest}
	stored[0].ID, stored[1].ID = 1, 2
	if pl := planOf(t, head+"01/15/2026,7,20\n", stored, nil); pl.Same != 1 || pl.Changes[0].Vest.ID != 2 {
		t.Fatalf("%+v", pl)
	}
	if pl := planOf(t, head+"01/15/2026,7,30\n", stored, nil); pl.Adds != 1 || pl.Changes[0].Reason == "" {
		t.Fatalf("other shares: %+v", pl)
	}
}

func TestSaleForTaxesInParts(t *testing.T) {
	const head = "Date Acquired,Date Sold,Quantity,Total Proceeds\n"
	vests := []Vest{{ID: 1, Date: "2026-01-15", Shares: sh(100), Withheld: sh(35), WithheldKnown: true}}
	pl := planOf(t, head+"01/15/2026,01/16/2026,20,6000\n01/15/2026,01/16/2026,15,4500\n01/15/2026,03/16/2026,5,1500\n", vests, nil)
	if pl.Skips != 2 || pl.Adds != 1 || pl.Changes[2].Action != "add" || pl.Changes[2].Reason != "" {
		t.Fatalf("%+v", pl)
	}
	if pl := planOf(t, head+"01/15/2026,01/16/2026,50,6000\n", vests, nil); pl.Adds != 1 || pl.Changes[0].Reason == "" {
		t.Fatalf("an early sale of another size: %+v", pl)
	}
}

func TestSalesWaitForTheWithheldCountAndStayDeleted(t *testing.T) {
	const file = "Date Acquired,Date Sold,Quantity,Total Proceeds\n01/15/2026,01/16/2026,35,10500\n"
	v := Vest{ID: 1, Date: "2026-01-15", Shares: sh(100)}
	if pl := planOf(t, file, []Vest{v}, nil); pl.Skips != 1 || !strings.Contains(pl.Changes[0].Reason, "withheld") {
		t.Fatalf("%+v", pl)
	}
	v.WithheldKnown = true
	p, err := parse([]byte(file), "AXP")
	if err != nil {
		t.Fatal(err)
	}
	if pl := plan(p, []Vest{v}, nil); pl.Adds != 1 {
		t.Fatalf("%+v", pl)
	}
	p.deleted = map[string]bool{p.rows[0].sale.Key + "G1": true} // deleted from a report with grants
	if pl := plan(p, []Vest{v}, nil); pl.Skips != 1 || !strings.Contains(pl.Changes[0].Reason, "deleted") {
		t.Fatalf("%+v", pl)
	}
	fees, err := parse([]byte(strings.Replace(file, "10500", "10498.75", 1)), "AXP")
	if err != nil {
		t.Fatal(err)
	}
	fees.deleted = p.deleted
	if pl := plan(fees, []Vest{v}, nil); pl.Skips != 1 {
		t.Fatalf("after fees: %+v", pl)
	}
}

func TestCorrectedSharesMatchANewerFile(t *testing.T) {
	for _, head := range []string{"Vest Date,Quantity,Grant Number\n01/15/2026,%s,G1\n", "Vest Date,Quantity,Order Number\n01/15/2026,%s,7\n"} {
		v := *planOf(t, strings.Replace(head, "%s", "20", 1), nil, nil).Changes[0].Vest
		v.ID, v.Source, v.Shares = 1, "manual", sh(25)
		if pl := planOf(t, strings.Replace(head, "%s", "25", 1), []Vest{v}, nil); pl.Adds != 0 {
			t.Fatalf("%+v", pl)
		}
	}
}

func TestOverviewSheetNextToDetails(t *testing.T) {
	over := table{name: "sheet 1", rows: [][]string{{"Vest Date", "Quantity"}, {"01/15/2026", "20"}, {"01/15/2026", "20"}}}
	det := table{name: "sheet 2", rows: [][]string{{"Vest Date", "Quantity", "Grant Number"}, {"01/15/2026", "20", "G1"}, {"01/15/2026", "20", "G2"}}}
	g1, g2 := table{name: "sheet 2", rows: det.rows[:2]}, table{name: "sheet 3", rows: [][]string{det.rows[0], det.rows[2]}}
	for _, tabs := range [][]table{{over, det}, {det, over}, {over, g1, g2}, {g1, g2, over}, {g1, over, g2}} {
		p, err := parseTables(tabs, "AXP")
		if err != nil {
			t.Fatal(err)
		}
		if pl := plan(p, nil, nil); pl.Adds != 2 || pl.Skips != 2 || p.rows[0].grant != "G1" || p.rows[1].grant != "G2" {
			t.Fatalf("%+v", pl)
		}
	}
}

func TestScheduledVestReleasedOnAnotherDay(t *testing.T) {
	v := *planOf(t, "Vest Date,Quantity,Grant Number\n08/15/2026,100,G1\n", nil, nil).Changes[0].Vest
	v.ID = 1
	const head = "Vest Date,Order Number,Grant Number,Quantity,Price,Shares Withheld\n"
	pl := planOf(t, head+"08/17/2026,7,G1,100,300,40\n", []Vest{v}, nil)
	if got := pl.Changes[0]; pl.Updates != 1 || got.Vest.ID != 1 || got.Vest.Date != "2026-08-17" || got.Reason == "" {
		t.Fatalf("%+v", pl)
	}
	stored := *pl.Changes[0].Vest
	if pl := planOf(t, head+"08/17/2026,7,G1,100,300,40\n", []Vest{stored}, nil); pl.Same != 1 {
		t.Fatalf("again: %+v", pl)
	}
	if pl := planOf(t, "Vest Date,Quantity,Grant Number\n08/15/2026,100,G1\n", []Vest{stored}, nil); pl.Same != 1 {
		t.Fatalf("the plan again: %+v", pl.Changes[0].Vest)
	}
	// An older download, from before the release, takes nothing back.
	if pl := planOf(t, "Vest Date,Quantity,Grant Number,Shares Withheld\n08/17/2026,100,G1,0\n", []Vest{stored}, nil); pl.Same != 1 {
		t.Fatalf("older file: %+v", pl.Changes[0].Vest)
	}
}

func TestSameGrantOnTwoSheetsInOtherOrder(t *testing.T) {
	head := []string{"Vest Date", "Quantity", "Grant Number"}
	g1, g2 := []string{"01/15/2026", "10", "G1"}, []string{"01/15/2026", "10", "G2"}
	p, err := parseTables([]table{{name: "sheet 1", rows: [][]string{head, g1}}, {name: "sheet 2", rows: [][]string{head, g2, g1}}}, "AXP")
	if err != nil {
		t.Fatal(err)
	}
	if pl := plan(p, nil, nil); pl.Adds != 2 || pl.Skips != 1 {
		t.Fatalf("%+v", pl)
	}
}

func TestLessThanOneShareForTaxes(t *testing.T) {
	v := Vest{ID: 1, Date: "2026-01-15", Grant: "G", Shares: sh(1), Withheld: sh(1) * 4 / 10, WithheldKnown: true}
	pl := planOf(t, "Date Acquired,Date Sold,Quantity,Total Proceeds\n01/15/2026,01/16/2026,0.4,120\n", []Vest{v}, nil)
	if pl.Adds != 0 || !strings.Contains(pl.Changes[0].Reason, "taxes") {
		t.Fatalf("%+v", pl)
	}
}

type memStore struct {
	Store
	vests []Vest
	quote Quote
}

func (m *memStore) Settings(context.Context) (Settings, Quote, bool, error) {
	return Settings{Symbol: "AXP"}, m.quote, true, nil
}
func (m *memStore) SaveSettings(_ context.Context, _ Settings, q Quote, _ time.Time) error {
	m.quote = q
	return nil
}
func (m *memStore) Vests(context.Context) ([]Vest, error) { return m.vests, nil }
func (m *memStore) Sales(context.Context) ([]Sale, error) { return nil, nil }

type oneBar struct{}

func (oneBar) RawDaily(_ context.Context, _ []string, _, to time.Time) (map[string][]market.Bar, market.Feed, string, error) {
	return map[string][]market.Bar{"AXP": {{Symbol: "AXP", Start: to.AddDate(0, 0, -1), Close: 300}}}, "", "", nil
}

func TestSplitLookupIsRetried(t *testing.T) {
	at := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)
	fail, calls := errors.New("timeout"), 0
	st := &memStore{vests: []Vest{{ID: 1, Date: "2026-01-15", Shares: sh(10), WithheldKnown: true}}}
	s := New(st, oneBar{}, func() time.Time { return at }, nil)
	s.Splits = func(context.Context, []string, time.Time, time.Time) ([]market.Split, error) {
		calls++
		return nil, fail
	}
	s.Tick(context.Background())
	s.Tick(context.Background())
	if v, err := s.View(context.Background()); err != nil || calls != 1 || !strings.Contains(v.SplitNote, "timeout") || v.Quote.Price == 0 {
		t.Fatalf("%d calls, %+v %v", calls, v, err)
	}
	fail, at = nil, at.Add(time.Hour)
	s.Tick(context.Background())
	s.Tick(context.Background())
	if v, err := s.View(context.Background()); err != nil || calls != 2 || v.SplitNote != "" {
		t.Fatalf("%d calls, %q %v", calls, v.SplitNote, err)
	}
}

func TestSameSaleWithOtherProceeds(t *testing.T) {
	vests := []Vest{{ID: 1, Date: "2026-01-15", Shares: sh(100), Withheld: sh(30), WithheldKnown: true}}
	sales := []Sale{{ID: 1, VestID: 1, Date: "2026-06-02", Shares: sh(30), Proceeds: 900_000, Source: "import", Key: "s|a"}}
	const head = "Date Acquired,Date Sold,Quantity,Net Proceeds\n01/15/2026,06/02/2026,30,"
	if pl := planOf(t, head+"8998.50\n", vests, sales); pl.Same != 1 || pl.Changes[0].Reason == "" {
		t.Errorf("after fees: %+v", pl)
	}
	if pl := planOf(t, head+"9500\n", vests, sales); pl.Adds != 1 || !strings.Contains(pl.Changes[0].Reason, "already here") {
		t.Errorf("another price: %+v", pl)
	}
}

func TestReleaseImportedBeforeThePlan(t *testing.T) {
	v := *planOf(t, "Vest Date,Order Number,Quantity,Price\n02/03/2026,7,10,300\n", nil, nil).Changes[0].Vest
	v.ID = 1
	if pl := planOf(t, "Vest Date,Quantity,Grant Number\n02/01/2026,10,G1\n", []Vest{v}, nil); pl.Adds != 0 || pl.Changes[0].Vest.Date != "2026-02-03" {
		t.Errorf("without a price: %+v", pl)
	}
	if pl := planOf(t, "Vest Date,Quantity,Grant Number,Price\n02/01/2026,10,G1,299\n", []Vest{v}, nil); pl.Adds != 1 || pl.Changes[0].Reason == "" {
		t.Errorf("with a price: %+v", pl)
	}
}

func TestPlaceholdersAreNotNames(t *testing.T) {
	const head = "Symbol,Vest Date,Quantity,Order Number,Grant Number,Price\n"
	pl := planOf(t, head+"--,2027-01-15,25,--,N/A,\n", nil, nil)
	if pl.Adds != 1 || pl.Changes[0].Vest.Grant != "" {
		t.Fatalf("%+v", pl)
	}
	v := *pl.Changes[0].Vest
	v.ID = 1
	if pl := planOf(t, head+"AXP,2027-01-15,25,ORD9,G1,300\n", []Vest{v}, nil); pl.Updates != 1 {
		t.Fatalf("%+v", pl)
	}
}

func TestOwnSaleOfAnotherGrantIsNotForTaxes(t *testing.T) {
	vests := []Vest{{ID: 1, Date: "2026-01-15", Shares: sh(10), Withheld: sh(4), WithheldKnown: true, Grant: "A"}, {ID: 2, Date: "2026-01-15", Shares: sh(10), WithheldKnown: true, Grant: "B"}}
	const file = "Date Acquired,Date Sold,Quantity,Total Proceeds,Grant Number\n01/15/2026,01/18/2026,4,1200,B\n"
	if pl := planOf(t, file, vests, nil); pl.Adds != 1 || pl.Changes[0].Sale.VestID != 2 {
		t.Fatalf("%+v", pl)
	}
	p, err := parse([]byte(file), "AXP")
	if err != nil {
		t.Fatal(err)
	}
	if p.asOf("2026-01-17"); len(p.rows) != 0 || len(p.skipped) != 1 {
		t.Fatalf("a sale in the future: %+v", p)
	}
}

func TestTaxSaleIsTheFirstOfTwoAlike(t *testing.T) {
	vests := []Vest{{ID: 1, Date: "2026-01-15", Shares: sh(100), Withheld: sh(35), WithheldKnown: true, Grant: "G2"}}
	const head = "Date Acquired,Date Sold,Quantity,Total Proceeds\n"
	pl := planOf(t, head+"01/15/2026,01/21/2026,35,11200\n01/15/2026,01/16/2026,35,10500\n", vests, nil)
	if pl.Changes[0].Action != "add" || pl.Changes[1].Action != "skip" {
		t.Fatalf("%+v", pl)
	}
	pl = planOf(t, "Date Acquired,Date Sold,Quantity,Total Proceeds,Grant Number\n01/15/2026,06/01/2026,50,15000,G1\n", vests, nil)
	if !strings.Contains(pl.Changes[0].Reason, "grant G1") {
		t.Fatalf("no hint about the other grant: %+v", pl)
	}
}

func TestAnotherGrantIsNotTheSameVest(t *testing.T) {
	const head = "Vest Date,Quantity,Price,Grant Number\n"
	v := Vest{ID: 1, Date: "2026-03-02", Shares: sh(10), Grant: "2024 award", Source: "manual"}
	if pl := planOf(t, head+"03/05/2026,10,300,2025 award\n", []Vest{v}, nil); pl.Adds != 1 || pl.Changes[0].Reason == "" {
		t.Errorf("days apart: %+v", pl)
	}
	if pl := planOf(t, head+"03/02/2026,10,300,2025 award\n", []Vest{v}, nil); pl.Updates != 1 || !strings.Contains(pl.Changes[0].Reason, "2025 award") {
		t.Errorf("same day: %+v", pl)
	}
	if _, err := parse([]byte("Vest Date,Quantity\n05/02/2026,10\n15/01/2026,10\n"), "AXP"); err == nil || !strings.Contains(err.Error(), "day first") {
		t.Errorf("day-first dates: %v", err)
	}
}

func TestMarketPriceDoesNotReplaceThePriceAtVest(t *testing.T) {
	v := *planOf(t, "Vest Date,Quantity,Price\n01/15/2026,10,300\n", nil, nil).Changes[0].Vest
	v.ID = 1
	if pl := planOf(t, "Vest Date,Quantity,Market Price\n01/15/2026,10,390\n", []Vest{v}, nil); pl.Same != 1 {
		t.Errorf("market price: %+v", pl.Changes[0].Vest)
	}
	if pl := planOf(t, "Vest Date,Quantity,Price\n01/15/2026,10,301\n", []Vest{v}, nil); pl.Updates != 1 || !strings.Contains(pl.Changes[0].Reason, "$300.00 to $301.00") {
		t.Errorf("corrected price: %+v", pl)
	}
}

func TestSmallImportTraps(t *testing.T) {
	if v := planOf(t, "Vest Date,Quantity,Shares Vested,Price,Vest Date FMV\n1/15/2026,100,25,0,312.44\n", nil, nil).Changes[0].Vest; v.Shares != sh(25) || v.Price != PriceFromFloat(312.44) {
		t.Errorf("general titles won over those of the vest: %+v", v)
	}
	if v := planOf(t, "Vest Date,Quantity,Price,Shares Withheld,Shares Sold To Cover\n01/15/2026,100,300,0,35\n", nil, nil).Changes[0].Vest; v.Withheld != sh(35) {
		t.Errorf("sold to cover: %+v", v)
	}
	if v := planOf(t, "Vest Date,Quantity,Price,Shares Withheld,Net Shares\n01/15/2026,100,300,0,60\n", nil, nil).Changes[0].Vest; v.Withheld != sh(40) || !v.WithheldKnown {
		t.Errorf("taxes in another column: %+v", v)
	}
	if q, err := parse([]byte("Vest Date,Quantity,Market Price\n01/31/2027,100,312\n"), "AXP"); err != nil {
		t.Error(err)
	} else if q.asOf("2026-12-21"); q.rows[0].vest.Price != 0 {
		t.Error("today's price became the price at a vest to come")
	}
	old := Vest{ID: 1, Date: "2026-01-15", Grant: "G1", Shares: sh(100), Key: "v|2026-01-15|100|G1"}
	if pl := planOf(t, "Vest Date,Quantity,Grant Number\n01/15/2026,200,G1\n", []Vest{old}, nil); pl.Changes[0].Reason == "" {
		t.Errorf("no hint after a split: %+v", pl)
	}
	bar := *planOf(t, "Vest Date,Quantity,Grant Number\n08/15/2026,100,2024|RSU\n", nil, nil).Changes[0].Vest
	bar.ID = 1
	if pl := planOf(t, "Vest Date,Quantity,Grant Number,Price\n08/17/2026,100,2024|RSU,300\n", []Vest{bar}, nil); pl.Updates != 1 {
		t.Errorf("grant with a bar: %+v", pl)
	}
	if pl := planOf(t, "Vest Date,Quantity,Price,Shares Withheld\n2027-01-15,25,--,N/A\n", nil, nil); pl.Adds != 1 || pl.Changes[0].Vest.Price != 0 || pl.Changes[0].Vest.WithheldKnown {
		t.Errorf("placeholders: %+v", pl)
	}
	if pl := planOf(t, "Vest Date,Transaction Type,Quantity\n01/15/2026,Release,100\n01/15/2026,Sell,35\n", nil, nil); pl.Adds != 1 {
		t.Errorf("a sale became a vest: %+v", pl)
	}
	p, err := parse([]byte("Vest Date,Quantity,Shares Withheld,Plan\n01/15/2027,20,0,Award\xAE \x96 A\n"), "AXP")
	if err != nil || p.rows[0].grant != "Award® – A" {
		t.Fatalf("Windows text: %+v %v", p, err)
	}
	if p.asOf("2026-12-21"); p.rows[0].vest.WithheldKnown {
		t.Error("0 withheld before the vest is not known yet")
	}
}

func TestSharesSoldForTaxesAreNotSubtractedTwice(t *testing.T) {
	vests := []Vest{{ID: 1, Date: "2026-01-15", Shares: sh(100), Withheld: sh(34.6), WithheldKnown: true}}
	pl := planOf(t, "Date Acquired,Date Sold,Quantity,Total Proceeds\n01/15/2026,01/16/2026,35,10500\n01/15/2026,06/16/2026,35,10500\n", vests, nil)
	if pl.Adds != 1 || pl.Skips != 1 || pl.Changes[0].Action != "skip" || !strings.Contains(pl.Changes[0].Reason, "taxes") {
		t.Fatalf("%+v", pl)
	}
}

func TestWorkbookWithOneSheetPerGrant(t *testing.T) {
	mk := func(rows ...[]string) table { return table{rows: rows} }
	head := []string{"Vest Date", "Quantity", "Grant Number"}
	a, b, c, d := mk(head), mk(head, []string{"01/15/2026", "20", "G1"}), mk(head, []string{"01/15/2026", "20", "G1"}, []string{"02/15/2026", "30", "G2"}),
		mk([]string{"Date Sold", "Date Acquired", "Quantity", "Proceeds"}, []string{"03/02/2026", "01/15/2026", "5", "100"})
	a.name, b.name, c.name, d.name = "sheet 1", "sheet 2", "sheet 3", "sheet 4"
	p, err := parseTables([]table{a, b, c, d}, "AXP")
	if err != nil {
		t.Fatal(err)
	}
	noGrant := func(name string) table {
		return table{name: name, rows: [][]string{{"Vest Date", "Quantity"}, {"01/15/2026", "20"}}}
	}
	if q, err := parseTables([]table{noGrant("sheet 1"), noGrant("sheet 2")}, "AXP"); err != nil {
		t.Fatal(err)
	} else if pl := plan(q, nil, nil); pl.Adds != 2 || pl.Changes[1].Reason == "" || pl.Changes[0].Vest.Key == pl.Changes[1].Vest.Key {
		t.Fatalf("without a grant column: %+v", pl)
	} else {
		stored := []Vest{*pl.Changes[0].Vest, *pl.Changes[1].Vest}
		stored[0].ID, stored[1].ID = 1, 2
		if again := planOf(t, "Vest Date,Quantity,Grant Number\n01/15/2026,20,A\n01/15/2026,20,B\n", stored, nil); again.Adds != 0 || again.Updates != 2 {
			t.Fatalf("the same vests in another report: %+v", again)
		}
	}
	pl := plan(p, nil, nil)
	if pl.Kind != "vests" || pl.Adds != 2 || pl.Skips != 2 || pl.Changes[1].Reason != "also on sheet 2" || !strings.Contains(pl.Changes[3].Reason, "sales") {
		t.Fatalf("%+v", pl)
	}
}

func TestParseXLSX(t *testing.T) {
	d1904, _ := time.Parse(time.DateOnly, "1904-01-01")
	if d, err := parseDate("44575", d1904); err != nil || d != "2026-01-15" {
		t.Fatalf("1904 dates: %s %v", d, err)
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	put := func(name, body string) {
		w, _ := z.Create(name)
		_, _ = w.Write([]byte(body))
	}
	put("xl/sharedStrings.xml", `<sst xmlns="x"><si><t>Release Date</t></si><si><r><t>Shares </t></r><r><t>Vested</t></r></si><si><t>Shares Withheld</t></si></sst>`)
	put("xl/worksheets/sheet1.xml", `<worksheet xmlns="x"><sheetData><row><c r="A1" t="inlineStr"><is><t>My report</t></is></c></row>
		<row><c r="A3" t="s"><v>0</v></c><c r="C3" t="s"><v>1</v></c><c r="D3" t="s"><v>2</v></c></row>
		<row><c r="A4"><v>46037</v></c><c r="C4"><v>12.5</v></c><c r="D4"><v>4.5</v></c></row></sheetData></worksheet>`)
	_ = z.Close()
	p, err := parse(buf.Bytes(), "AXP")
	if err != nil {
		t.Fatal(err)
	}
	if v := p.rows[0].vest; len(p.rows) != 1 || v.Date != "2026-01-15" || v.Shares != sh(12.5) || v.Withheld != sh(4.5) {
		t.Fatalf("rows %+v", p.rows)
	}
}

func TestParseRefusesWhatItCannotUse(t *testing.T) {
	for name, c := range map[string]struct{ body, want string }{
		"pdf":                    {"%PDF-1.7", "PDF files"},
		"empty":                  {"", "empty"},
		"other":                  {"Hello,World\n1,2\n", "no vest"},
		"sales without the vest": {"Execution Date,Order Number,Plan,Type,Order Status,Price,Quantity\n01/02/2026,1,AXP,Sale,Complete,$1,2\n", "Execution Date"},
		"zip":                    {"PK\x03\x04junk", "cannot be read"},
	} {
		if _, err := parse([]byte(c.body), "AXP"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
