package app

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/autoinvest"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/invest"
	"github.com/jhedlund79/gopher-capital/backend/internal/live"
	"github.com/jhedlund79/gopher-capital/backend/internal/safeguards"
)

// autoinvestShared are the readiness items that monthly investing needs too.
// The others are about the trading strategy: its 30-day run, its profit check
// and the paid data feed.
var autoinvestShared = []string{"kill_switch_tested", "kill_switch_off", "api_token", "loopback", "alerts", "backups"}

// sharedItems picks them. A missing one is an error, so renaming an item can
// never drop a requirement unnoticed.
func sharedItems(items []safeguards.Item) ([]autoinvest.Item, error) {
	out := make([]autoinvest.Item, 0, len(autoinvestShared))
	for _, id := range autoinvestShared {
		i := slices.IndexFunc(items, func(it safeguards.Item) bool { return it.ID == id })
		if i < 0 {
			return nil, fmt.Errorf("the readiness list has no %q", id)
		}
		out = append(out, autoinvest.Item{Title: items[i].Title, Met: items[i].Status == "met", Detail: items[i].Detail})
	}
	return out, nil
}

// buildAutoinvest wires monthly investing (D-077): its own Alpaca account, its
// own lock and limit. A problem here never stops the trading strategy.
func (a *App) buildAutoinvest(ctx context.Context) {
	log := a.log.With("component", "autoinvest")
	o := autoinvest.Options{Store: a.db.Insights(), Mode: a.cfg.AutoinvestMode, DryRun: a.cfg.AutoinvestDryRun, Logger: log,
		MarkerPath: filepath.Join(filepath.Dir(a.cfg.DatabasePath), "autoinvest-armed"),
		Calendar:   a.market.Calendar,
		Kill: func(ctx context.Context) (string, error) {
			k, err := a.guards.KillSwitchState(ctx)
			if err != nil || !k.Engaged {
				return "", err
			}
			if k.Reason == "" {
				return "engaged", nil
			}
			return k.Reason, nil
		},
		Shared: func(ctx context.Context) ([]autoinvest.Item, error) {
			r, err := a.guards.Readiness(ctx)
			if err != nil {
				return nil, err
			}
			return sharedItems(r.Items)
		},
		Alert: func(ctx context.Context, title, body string) { a.alerts.Send(ctx, "live", title, body) },
		Audit: func(ctx context.Context, action string, details map[string]any) {
			a.auditAs(ctx, "autoinvest", action, details)
		},
	}
	if a.cfg.AlpacaConfigured() {
		o.Data, o.Quotes = a.market, a.market.RefreshQuotes
		if a.invest != nil {
			o.Simulate = func(ctx context.Context, targets []invest.Target) (*invest.Simulation, error) {
				return a.invest.Simulate(ctx, targets, "none", 10)
			}
		}
	}
	if a.paper != nil {
		o.OtherAccount = accountID(a.paper)
	}
	api, problem := a.autoinvestAccount(ctx)
	if problem != "" {
		log.Warn("monthly investing is not connected", "reason", problem)
	}
	if api != nil { // a nil *Client in the interface would not be nil
		o.API = api
	}
	o.APIError = problem
	s, err := autoinvest.New(ctx, o)
	if err != nil {
		log.Error("monthly investing is off", "err", err)
		return
	}
	a.autoinvest = s
}

// autoinvestAccount builds the client of its own account, bound to the paper
// or the real-money host by the mode.
func (a *App) autoinvestAccount(ctx context.Context) (*alpacapaper.Client, string) {
	var c *alpacapaper.Client
	var err error
	switch a.cfg.AutoinvestMode {
	case autoinvest.ModePaper:
		if a.cfg.AutoinvestPaperKeyID == "" || a.cfg.AutoinvestPaperSecretKey == "" {
			return nil, "AUTOINVEST_PAPER_KEY_ID and AUTOINVEST_PAPER_SECRET_KEY are not set in .env"
		}
		c, err = alpacapaper.NewClient(alpacapaper.ClientConfig{KeyID: a.cfg.AutoinvestPaperKeyID, SecretKey: a.cfg.AutoinvestPaperSecretKey})
	case autoinvest.ModeLive:
		keys, kerr := live.KeychainKeys(ctx, a.cfg.AutoinvestKeychainService, keychainRunner)
		if kerr != nil {
			a.log.Warn("monthly investing: Keychain", "err", kerr)
			return nil, "the live keys are not in the Keychain. Run make autoinvest-keys"
		}
		if c, err = alpacapaper.NewLiveClient(alpacapaper.ClientConfig{KeyID: keys.KeyID, SecretKey: keys.Secret}); err == nil {
			a.log.Warn("MONTHLY INVESTING USES THE REAL-MONEY ACCOUNT: orders need arming", "dry_run", a.cfg.AutoinvestDryRun, "host", alpacapaper.LiveHost)
		}
	default:
		return nil, ""
	}
	if err != nil {
		return nil, err.Error()
	}
	return c, ""
}

// accountID reads an account's id once; it never changes for the same keys.
func accountID(c *alpacapaper.Client) func(ctx context.Context) (string, error) {
	var mu sync.Mutex
	var id string
	return func(ctx context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if id != "" {
			return id, nil
		}
		acct, err := c.Account(ctx)
		if err != nil {
			return "", err
		}
		id = acct.ID
		return id, nil
	}
}

func (a *App) autoinvestLoop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		c, cancel := context.WithTimeout(ctx, 3*time.Minute)
		a.autoinvest.Tick(c)
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
