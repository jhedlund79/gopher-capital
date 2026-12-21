// Command marketcheck verifies Alpaca market-data access with the keys in
// .env. It only reads data (GET requests); it never places orders and never
// prints the keys. Run from the repository root: make market-check
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/config"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market/alpaca"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
)

func main() {
	envFile := flag.String("env-file", ".env", "optional .env file")
	symbols := flag.String("symbols", "", "comma-separated symbols (default: MARKET_SYMBOLS)")
	store := flag.Bool("store", false, "also save the fetched data into DATABASE_PATH")
	flag.Parse()
	if err := run(os.Stdout, *envFile, *symbols, *store); err != nil {
		fmt.Fprintln(os.Stderr, "FAILED:", err)
		os.Exit(1)
	}
}

func run(w io.Writer, envFile, symbolsFlag string, store bool) error {
	cfg, err := config.Load(envFile)
	if err != nil {
		return err
	}
	if !cfg.AlpacaConfigured() {
		return errors.New(missingKeysHelp())
	}
	syms := cfg.MarketSymbols
	if symbolsFlag != "" {
		syms = nil
		for _, s := range strings.Split(symbolsFlag, ",") {
			if s = strings.ToUpper(strings.TrimSpace(s)); s != "" {
				syms = append(syms, s)
			}
		}
	}
	tf := market.Timeframe(cfg.MarketTimeframe)
	feed := market.Feed(cfg.AlpacaDataFeed)

	client, err := alpaca.New(alpaca.Config{
		KeyID: cfg.AlpacaAPIKey, SecretKey: cfg.AlpacaSecretKey,
		DataURL: cfg.AlpacaDataURL, TradingURL: cfg.AlpacaTradingURL,
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	now := time.Now()

	fmt.Fprintf(w, "MicroTrader AI market-data check (read-only)\n")
	fmt.Fprintf(w, "  data: %s  live feed: %s  history feed: %s  calendar/assets: %s\n\n", cfg.AlpacaDataURL, feed, cfg.AlpacaHistoryFeed, cfg.AlpacaTradingURL)

	// 1. Calendar.
	sessions, err := client.Calendar(ctx, now.AddDate(0, 0, -10), now.AddDate(0, 0, 10))
	if err != nil {
		return fmt.Errorf("calendar: %w", err)
	}
	cal := market.NewCalendar(sessions, market.ExchangeDate(now.AddDate(0, 0, -10)), market.ExchangeDate(now.AddDate(0, 0, 10)))
	st := cal.StatusAt(now, market.ExchangeDate(now))
	fmt.Fprintf(w, "[ok] calendar: %d sessions in ±10 days; market is %s\n", len(sessions), openWord(st.IsOpen))
	if !st.NextOpen.IsZero() {
		fmt.Fprintf(w, "     next open %s, next close %s\n", local(st.NextOpen), local(st.NextClose))
	}
	for _, s := range sessions {
		if s.EarlyClose {
			fmt.Fprintf(w, "     early close: %s at %s\n", s.Date, local(s.Close))
		}
	}
	sess, ok := cal.SessionAt(now)
	if !ok {
		if sess, ok = cal.Previous(now); !ok {
			return errors.New("no recent session in calendar")
		}
	}
	fmt.Fprintf(w, "     checking bars for session %s\n\n", sess.Date)

	// 2. Assets, bars and quotes per symbol.
	failures := 0
	barsBySym, err := client.Bars(ctx, market.BarsRequest{Symbols: syms, Timeframe: tf, Start: sess.Open, End: minTime(now, sess.Close), Feed: feed})
	if err != nil {
		return fmt.Errorf("bars: %w", err)
	}
	quotes, err := client.LatestQuotes(ctx, syms, feed)
	if err != nil {
		return fmt.Errorf("latest quotes: %w", err)
	}
	for _, sym := range syms {
		a, err := client.Asset(ctx, sym)
		if err != nil {
			fmt.Fprintf(w, "[!!] %-6s asset lookup failed: %v\n", sym, err)
			failures++
			continue
		}
		rep, err := market.ValidateSeries(sym, tf, sess, barsBySym[sym], now, market.ValidationConfig{})
		if err != nil {
			return err
		}
		mark := "ok"
		if !rep.Usable || !a.Tradable {
			mark, failures = "!!", failures+1
		}
		fmt.Fprintf(w, "[%s] %-6s %-8s tradable=%-5v bars %d/%d (%.0f%%) stale=%v", mark, sym, a.Exchange, a.Tradable, rep.Present, rep.Expected, 100*rep.Coverage, rep.Stale)
		if q, ok := quotes[sym]; ok {
			fmt.Fprintf(w, "  quote %.2f/%.2f age %s", q.BidPrice, q.AskPrice, now.Sub(q.Time).Round(time.Second))
		} else {
			fmt.Fprintf(w, "  no quote")
		}
		fmt.Fprintln(w)
		for _, iss := range rep.Issues {
			fmt.Fprintf(w, "       %s %s: %s\n", iss.Severity, iss.Code, iss.Message)
		}
	}
	if feed == market.FeedIEX {
		fmt.Fprintln(w, "\nNote: on the free plan the IEX feed covers only IEX-exchange trades, so some 5-minute bars are normally missing for quieter symbols.")
	}

	// 3. History feed (backtests and history downloads).
	hist := market.Feed(cfg.AlpacaHistoryFeed)
	if hist == market.FeedSIP && len(syms) > 0 {
		end := now.Add(-market.SIPDelay - time.Minute)
		_, err := client.Bars(ctx, market.BarsRequest{Symbols: syms[:1], Timeframe: tf, Start: end.AddDate(0, 0, -5), End: end, Feed: market.FeedSIP})
		switch {
		case err == nil:
			fmt.Fprintf(w, "\n[ok] history feed: SIP bars allowed for these keys (backtests use the consolidated tape)\n")
		case errors.Is(err, market.ErrNotPermitted):
			fmt.Fprintf(w, "\n[--] history feed: Alpaca refused SIP history for these keys, so backtests fall back to IEX (%v)\n", err)
		default:
			fmt.Fprintf(w, "\n[!!] history feed: SIP check failed: %v\n", err)
			failures++
		}
	} else {
		fmt.Fprintf(w, "\n[ok] history feed: %s\n", hist)
	}

	if store {
		db, err := storage.Open(ctx, cfg.DatabasePath)
		if err != nil {
			return err
		}
		defer db.Close()
		svc := market.NewService(client, db.Market(), market.ServiceConfig{Feed: feed})
		rep := svc.Sync(ctx, market.SyncRequest{Symbols: syms, Timeframe: tf, Lookback: 5 * 24 * time.Hour, Assets: true})
		stored := 0
		for _, b := range rep.Bars {
			stored += b.Stored
		}
		fmt.Fprintf(w, "\n[%s] stored %d bars into %s\n", map[bool]string{true: "ok", false: "!!"}[rep.OK], stored, cfg.DatabasePath)
		if !rep.OK {
			failures++
		}
	}

	if failures > 0 {
		return fmt.Errorf("%d check(s) need attention (see [!!] lines)", failures)
	}
	fmt.Fprintln(w, "\nAll checks passed.")
	return nil
}

func openWord(open bool) string {
	if open {
		return "OPEN"
	}
	return "closed"
}

func local(t time.Time) string { return t.In(market.Exchange).Format("Mon Jan 2 15:04 MST") }

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// missingKeysHelp explains where keys were looked for, naming variables
// but never printing any value.
func missingKeysHelp() string {
	msg := "Alpaca keys not found. Expected ALPACA_API_KEY and ALPACA_SECRET_KEY (or APCA_API_KEY_ID / APCA_API_SECRET_KEY) with non-empty values."
	if config.EnvFileUsed == "" {
		wd, _ := os.Getwd()
		return msg + " No .env file was found in " + wd + " or its parent: run from the repo root, where .env should be."
	}
	var alpaca []string
	for _, k := range config.EnvKeysFound {
		if strings.Contains(k, "ALPACA") || strings.HasPrefix(k, "APCA") {
			alpaca = append(alpaca, k)
		}
	}
	return fmt.Sprintf("%s Read %s; Alpaca-looking variable names in it: %v (values not shown). Check the names match and the values are not empty or commented out.", msg, config.EnvFileUsed, alpaca)
}
