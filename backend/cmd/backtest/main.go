// Command backtest replays stored history through the strategy, risk engine
// and simulated broker, prints the metrics and saves the run (it then shows
// on the dashboard's Backtesting page). With -fetch it first downloads the
// calendar and bars it needs from Alpaca (read-only market data).
// Run from the repository root: make backtest FROM=2026-11-01 TO=2026-11-30
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/app"
	"github.com/jhedlund79/gopher-capital/backend/internal/backtest"
	"github.com/jhedlund79/gopher-capital/backend/internal/config"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

func main() {
	envFile := flag.String("env-file", ".env", "optional .env file")
	from := flag.String("from", "", "first exchange date YYYY-MM-DD (default: 30 days before -to)")
	to := flag.String("to", "", "last exchange date YYYY-MM-DD (default: yesterday)")
	symbols := flag.String("symbols", "", "comma-separated symbols (default: MARKET_SYMBOLS)")
	name := flag.String("name", "", "optional run name")
	fetch := flag.Bool("fetch", false, "download missing calendar and bars from Alpaca first")
	profile := flag.String("profile", "", "risk profile: conservative, balanced or aggressive (default: current settings)")
	strats := flag.String("strategies", "", "comma-separated strategy IDs to replay together, e.g. momentum,orb (default: the enabled ones)")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Stdout, *envFile, *from, *to, *symbols, *name, *profile, *strats, *fetch); err != nil {
		fmt.Fprintln(os.Stderr, "FAILED:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, w io.Writer, envFile, from, to, symbols, name, profile, strats string, fetch bool) error {
	cfg, err := config.Load(envFile)
	if err != nil {
		return err
	}
	now := time.Now().In(market.Exchange)
	if to == "" {
		to = now.AddDate(0, 0, -1).Format(time.DateOnly)
	}
	if from == "" {
		t, err := time.Parse(time.DateOnly, to)
		if err != nil {
			return fmt.Errorf("to: %w", err)
		}
		from = t.AddDate(0, 0, -30).Format(time.DateOnly)
	}
	req := backtest.Request{Name: name, From: from, To: to, Symbols: cfg.MarketSymbols, Profile: strings.ToLower(strings.TrimSpace(profile))}
	if symbols != "" {
		req.Symbols = nil
		for _, s := range strings.Split(symbols, ",") {
			if s = strings.ToUpper(strings.TrimSpace(s)); s != "" {
				req.Symbols = append(req.Symbols, s)
			}
		}
	}
	for _, s := range strings.Split(strats, ",") {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			req.Strategies = append(req.Strategies, s)
		}
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	a, err := app.New(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer a.Close()

	fmt.Fprintf(w, "Backtest %s..%s on %s (%s bars)%s\n", req.From, req.To, strings.Join(req.Symbols, ","), cfg.MarketTimeframe,
		map[bool]string{true: ", fetching history first", false: ""}[fetch])
	res, err := a.Backtest(ctx, req, fetch)
	if err != nil {
		return err
	}
	m := res.Metrics
	fmt.Fprintf(w, "\nStrategy %s\n", res.StrategyID)
	fmt.Fprintf(w, "Run %s  (%d sessions, %.1fs, fingerprint %s)\n", res.ID, m.Sessions, float64(res.DurationMs)/1000, res.Fingerprint)
	fmt.Fprintf(w, "  Equity       %s -> %s   net %s (%+.2f%%)\n", m.StartingCapital, m.FinalEquity, m.NetPnL, m.ReturnPct)
	fmt.Fprintf(w, "  Trades       %d   wins %d   losses %d   win rate %.0f%%\n", m.Trades, m.Wins, m.Losses, m.WinRate*100)
	fmt.Fprintf(w, "  Avg win/loss %s / %s   expectancy %s   profit factor %.2f\n", m.AvgWin, m.AvgLoss, m.Expectancy, m.ProfitFactor)
	fmt.Fprintf(w, "  Max drawdown %s (%.2f%%)   fees %s\n", m.MaxDrawdown, m.MaxDrawdownPct, m.Fees)
	fmt.Fprintf(w, "  Entry signals %d   rejected by risk %d %v\n", m.Signals, m.EntriesRejected, m.RejectionReasons)
	fmt.Fprintf(w, "  Exits        %v\n", m.ExitReasons)
	for _, g := range m.ByStrategy {
		fmt.Fprintf(w, "  %-12s %d trades   net %s   win rate %.0f%%\n", g.Key, g.Trades, g.NetPnL, g.WinRate*100)
	}
	fmt.Fprintf(w, "  Buy & hold   %s (%+.2f%%) for the same symbols, equal weight, no costs\n", m.BuyHoldPnL, m.BuyHoldReturnPct)
	fmt.Fprintln(w, "\n  Symbol  move      bars   scans  usable  entry signals  blocked by risk / skipped / most-failed entry rules")
	for _, sym := range req.Symbols {
		d, bh := res.Diagnostics[sym], res.BuyHold[sym]
		fmt.Fprintf(w, "  %-6s  %+7.2f%%  %5d  %6d  %6d  %13d  %v / %v / %v\n", sym, bh.ReturnPct, d.BarsInRange, d.Scans, d.Evaluated,
			d.EntrySignals, d.RiskBlocked, d.Skipped, d.FailedChecks)
	}
	for _, warn := range res.Warnings {
		fmt.Fprintf(w, "  Warning: %s\n", warn)
	}
	fmt.Fprintln(w, "\nSaved. Open the dashboard's Backtesting page to see the equity curve and trades.")
	return nil
}
