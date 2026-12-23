package strategy

// retired lists the strategies that may never trade real money, with the
// reason (D-079). They keep working in the simulator, on the paper account
// and in backtests, so a running test can finish. Taking one off this list
// is the owner's decision.
var retired = map[string]string{
	MomentumID: "Retired on 2026-12-23: in the 2026 backtest it made almost nothing even without trading costs, and lost 24.9% with them.",
}

// Retired returns why a strategy was retired ("" and false if it was not).
func Retired(id string) (string, bool) {
	why, ok := retired[id]
	return why, ok
}
