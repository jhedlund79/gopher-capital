package money

import "testing"

func TestRounding(t *testing.T) {
	cases := []struct {
		in       float64
		up, down Cents
		nearest  Cents
	}{
		{1.005, 101, 100, 101},
		{100.10, 10010, 10010, 10010},
		{0.0149, 2, 1, 1},
		{187.234, 18724, 18723, 18723},
	}
	for _, c := range cases {
		if got := Up(c.in); got != c.up {
			t.Errorf("Up(%v)=%v want %v", c.in, got, c.up)
		}
		if got := Down(c.in); got != c.down {
			t.Errorf("Down(%v)=%v want %v", c.in, got, c.down)
		}
	}
	if Nearest(2.675) != 268 && Nearest(2.675) != 267 {
		t.Fatal("nearest broken")
	}
}

func TestStringAndBps(t *testing.T) {
	if s := Cents(-5).String(); s != "-$0.05" {
		t.Fatal(s)
	}
	if s := Cents(123456).String(); s != "$1234.56" {
		t.Fatal(s)
	}
	if got := MulBpsUp(10000, 0.3); got != 1 { // $100 * 0.3bps = 0.3c -> 1c
		t.Fatal(got)
	}
	if got := MulBpsUp(0, 5); got != 0 {
		t.Fatal(got)
	}
	if FromDollars(1000) != 100000 {
		t.Fatal("dollars")
	}
}
