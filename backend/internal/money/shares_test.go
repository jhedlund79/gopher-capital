package money

import (
	"encoding/json"
	"testing"
)

func TestShares(t *testing.T) {
	if got := SharesFor(25000, 28602); got != 874064 { // $250 at $286.02 = 0.874064 shares
		t.Fatalf("SharesFor = %d", got)
	}
	q := Shares(874064)
	if ValueUp(28602, q) != 25000 || ValueDown(28602, q) != 24999 {
		t.Fatalf("value up/down = %d/%d", ValueUp(28602, q), ValueDown(28602, q))
	}
	if WholeShares(3).String() != "3" || q.String() != "0.874064" || Shares(-1500000).String() != "-1.5" {
		t.Fatalf("String: %s %s", WholeShares(3), q)
	}
	b, _ := json.Marshal(map[string]Shares{"q": q})
	if string(b) != `{"q":0.874064}` {
		t.Fatalf("json %s", b)
	}
	var back struct{ Q Shares }
	if err := json.Unmarshal([]byte(`{"Q":2}`), &back); err != nil || back.Q != WholeShares(2) {
		t.Fatalf("unmarshal %v %v", back.Q, err)
	}
	if Prorate(1000, ShareUnit/4, ShareUnit) != 250 || Prorate(1000, ShareUnit, ShareUnit) != 1000 {
		t.Fatal("prorate")
	}
	if SharesFromFloat(100) != WholeShares(100) {
		t.Fatal("from float")
	}
	// No overflow on large but realistic amounts: $10M of a $5 stock.
	if v := ValueUp(500, SharesFor(1_000_000_000, 500)); v != 1_000_000_000 {
		t.Fatalf("large value %d", v)
	}
}
