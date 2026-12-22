package invest

// Mix is a ready-made portfolio to start from. The lists are examples picked
// by hand in December 2026, not advice: looking back they do well partly
// because today's well-known companies are yesterday's winners.
type Mix struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Horizon     string   `json:"horizon"` // long | medium
	Description string   `json:"description"`
	Holdings    []Target `json:"holdings"`
	Rebalance   string   `json:"rebalance"`
}

// Mixes are the ready-made portfolios.
var Mixes = []Mix{
	{ID: "sp500", Name: "S&P 500", Horizon: "long", Rebalance: "none",
		Description: "The 500 largest US companies through one fund, SPY. This is also what every portfolio is compared with.",
		Holdings:    []Target{{"SPY", 10_000}}},
	{ID: "market", Name: "Whole market", Horizon: "long", Rebalance: "yearly",
		Description: "US stocks, foreign stocks and some bonds through three broad funds. The plain choice to compare everything else with.",
		Holdings:    []Target{{"VTI", 6000}, {"VXUS", 3000}, {"BND", 1000}}},
	{ID: "quality", Name: "Large steady companies", Horizon: "long", Rebalance: "yearly",
		Description: "Ten very large, profitable US companies from different industries.",
		Holdings:    equal("MSFT", "AAPL", "GOOGL", "BRK.B", "JPM", "V", "JNJ", "COST", "HD", "PG")},
	{ID: "dividend", Name: "Dividend payers", Horizon: "long", Rebalance: "yearly",
		Description: "Ten companies known for paying a dividend for decades. Dividends are reinvested.",
		Holdings:    equal("KO", "PEP", "JNJ", "PG", "MCD", "WMT", "LOW", "ABBV", "CVX", "ITW")},
	{ID: "growth", Name: "Fast growers", Horizon: "medium", Rebalance: "quarterly",
		Description: "Ten large growth companies, mostly technology. Expect big swings.",
		Holdings:    equal("NVDA", "MSFT", "AMZN", "META", "GOOGL", "AVGO", "LLY", "NFLX", "CRM", "AMD")},
	{ID: "sectors", Name: "Sector spread", Horizon: "medium", Rebalance: "quarterly",
		Description: "Eight industry funds in equal parts, so no single industry decides the result.",
		Holdings:    equal("XLK", "XLV", "XLF", "XLI", "XLE", "XLP", "XLY", "XLU")},
}

// equal splits the money evenly.
func equal(symbols ...string) []Target {
	out := make([]Target, len(symbols))
	for i, s := range symbols {
		out[i] = Target{Symbol: s, WeightBps: 10_000 / len(symbols)}
	}
	return out
}
