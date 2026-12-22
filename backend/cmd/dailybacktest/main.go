// Command dailybacktest tests the daily strategies (D-067) on all the free
// daily history Alpaca has and prints them next to holding SPY. It only reads
// market data: no broker and no orders. With -db it also compares them with
// the longest intraday backtest saved in that database; point it at a copy
// when the app is running, because opening a database upgrades its schema.
// Run from the repository root: make daily-backtest
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/app"
	"github.com/jhedlund79/microtrader-ai/backend/internal/config"
	"github.com/jhedlund79/microtrader-ai/backend/internal/daily"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market/alpaca"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
)

func main() {
	envFile := flag.String("env-file", ".env", "optional .env file")
	db := flag.String("db", "", "database (a copy) with saved intraday backtests to compare with")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Stdout, *envFile, *db); err != nil {
		fmt.Fprintln(os.Stderr, "FAILED:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, w io.Writer, envFile, dbPath string) error {
	cfg, err := config.Load(envFile)
	if err != nil {
		return err
	}
	if !cfg.AlpacaConfigured() {
		return daily.ErrUnavailable
	}
	client, err := alpaca.New(alpaca.Config{KeyID: cfg.AlpacaAPIKey, SecretKey: cfg.AlpacaSecretKey, DataURL: cfg.AlpacaDataURL, TradingURL: cfg.AlpacaTradingURL})
	if err != nil {
		return err
	}
	monthly := money.Nearest(cfg.MarketDataMonthlyCost)
	o := daily.Options{Base: ctx, MonthlyData: monthly,
		Data: market.NewService(client, nil, market.ServiceConfig{Feed: market.Feed(cfg.AlpacaDataFeed), HistoryFeed: market.Feed(cfg.AlpacaHistoryFeed)})}
	if dbPath != "" {
		db, err := storage.Open(ctx, dbPath)
		if err != nil {
			return err
		}
		defer db.Close()
		set, _, err := app.LoadSettings(ctx, cfg, db)
		if err != nil {
			return err
		}
		o.Symbols = set.Symbols
		o.Intraday = func(ctx context.Context) (*daily.Intraday, error) {
			return app.LongestIntraday(ctx, db.Backtests(), set.Symbols(), "", "", nil, money.FromDollars(int64(cfg.SimulationStartingCapital)), monthly)
		}
	}
	s := daily.New(ctx, o)
	if err := s.StartBacktest(); err != nil {
		return err
	}
	for s.View().Status.Running {
		time.Sleep(50 * time.Millisecond)
	}
	if e := s.View().Status.LastError; e != "" {
		return fmt.Errorf("%s", e)
	}
	v := s.View()
	print(w, v.Backtest)
	if dbPath != "" && v.Backtest.Intraday == nil {
		fmt.Fprintln(w, "\nNo saved intraday backtest on exactly these symbols to compare with:", strings.Join(v.Symbols, " "))
	}
	return nil
}

func print(w io.Writer, b *daily.Backtest) {
	fmt.Fprintf(w, "Daily strategies %s..%s (%s bars), %s start, %.0f bps each way\n", b.From, b.To, b.Feed, b.Capital, b.CostBps)
	if b.Note != "" {
		fmt.Fprintln(w, b.Note)
	}
	row := func(name string, cagr, dd, vol, sharpe float64, final money.Cents, extra string) {
		fmt.Fprintf(w, "%-26s %6.1f%%/yr  worst drop %5.1f%%  volatility %5.1f%%  Sharpe %.2f  end %s%s\n", name, cagr*100, dd*100, vol*100, sharpe, final, extra)
	}
	row("Hold "+b.Benchmark, b.BenchStats.CAGR, b.BenchStats.MaxDrawdown, b.BenchStats.Volatility, b.BenchStats.Sharpe, b.BenchFinal, "")
	for _, r := range b.Rules {
		row(r.Name, r.Stats.CAGR, r.Stats.MaxDrawdown, r.Stats.Volatility, r.Stats.Sharpe, r.Final,
			fmt.Sprintf("  trades %d (%d won)  in market %.0f%%  costs %s", r.Trades, r.Wins, r.InMarket*100, r.Costs))
	}
	for _, r := range b.Rules {
		fmt.Fprintf(w, "\n%s: %s\n", r.Name, r.VerdictMsg)
		for _, p := range append(r.Halves, r.Years...) {
			fmt.Fprintf(w, "  %-26s %+7.1f%%   %s %+7.1f%%\n", p.Label, p.Rule*100, b.Benchmark, p.Benchmark*100)
		}
	}
	if in := b.Intraday; in != nil {
		fmt.Fprintf(w, "\nIntraday strategy as in the newest saved run, backtest %s..%s, %d sessions, %d trades: %+.1f%%, after %s of real-time data %+.1f%%\n",
			in.From, in.To, in.Sessions, in.Trades, in.Return*100, in.DataCost, in.ReturnAfterData*100)
		if in.Note != "" {
			fmt.Fprintln(w, in.Note)
		} else {
			fmt.Fprintf(w, "Same dates: %s %+.1f%%", b.Benchmark, *in.Benchmark*100)
			for _, r := range b.Rules {
				fmt.Fprintf(w, "  %s %+.1f%%", r.Name, *r.SameDates*100)
			}
			fmt.Fprintln(w)
		}
	}
	fmt.Fprintln(w)
	for _, c := range b.Caveats {
		fmt.Fprintln(w, "-", c)
	}
}
