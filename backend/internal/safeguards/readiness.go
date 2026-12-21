package safeguards

import (
	"context"
	"fmt"
	"time"
)

// Item is one live-readiness checklist entry. Arming live trading
// (internal/live) needs every non-info item met; meeting them does not by
// itself arm anything.
type Item struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"` // met | not_met | info
	Detail string `json:"detail"`
}

// Readiness is the live-readiness checklist.
type Readiness struct {
	// LiveTradingAllowed is true only when the live broker is configured
	// and every requirement is met, i.e. Jason could arm it. It never arms
	// anything by itself (D-057).
	LiveTradingAllowed bool      `json:"live_trading_allowed"`
	Summary            string    `json:"summary"`
	Met                int       `json:"met"`
	Total              int       `json:"total"`
	Items              []Item    `json:"items"`
	CheckedAt          time.Time `json:"checked_at"`
}

func status(ok bool) string {
	if ok {
		return "met"
	}
	return "not_met"
}

// Readiness reports what is required before Jason can arm live trading.
// It changes nothing.
func (m *Manager) Readiness(ctx context.Context) (Readiness, error) {
	st := m.d.Static
	now := m.d.Now().UTC()
	var items []Item
	add := func(id, title string, ok bool, detail string) {
		items = append(items, Item{ID: id, Title: title, Status: status(ok), Detail: detail})
	}
	info := func(id, title, detail string) {
		items = append(items, Item{ID: id, Title: title, Status: "info", Detail: detail})
	}

	add("authorization", "Real money switched on by Jason (TRADING_MODE=live and LIVE_TRADING_ENABLED=true)", st.LiveBrokerActive,
		map[bool]string{true: "Set in .env by Jason (D-057). Real orders still need arming and LIVE_DRY_RUN=false.",
			false: "Not set. Building the live broker was authorized (D-057); switching it on is Jason's step after the paper soak."}[st.LiveBrokerActive])
	add("live_broker", "Live broker built, tested and locked", true,
		"D-057: a client that can only reach api.alpaca.markets, live keys from the macOS Keychain, arming with a typed phrase, a capital cap and dry run by default.")
	info("live_locked", "Live trading lock", fmt.Sprintf("LIVE_TRADING_ENABLED=%v. Only Jason can change it in .env; no setting, AI output, autopilot change or restart can. Entries also need `make arm-live`.", st.LiveTradingEnabled))
	routed := st.PaperBrokerActive || st.LiveBrokerActive
	add("paper_broker", "Orders routed to a real Alpaca account", routed,
		map[bool]string{true: map[bool]string{true: "TRADING_MODE=live: orders go to the live account through the arming gate.",
			false: "TRADING_MODE=paper and PAPER_BROKER_ENABLED=true: real order routing with virtual money."}[st.LiveBrokerActive],
			false: "Using the internal simulator. Set TRADING_MODE=paper and PAPER_BROKER_ENABLED=true to test real order routing."}[routed])
	days := 0
	if m.d.CompletedSessionDays != nil {
		days = m.d.CompletedSessionDays(ctx)
	}
	add("track_record", "A completed 30-day forward session", days >= 30,
		map[bool]string{true: fmt.Sprintf("Longest completed session: %d days.", days), false: "No 30-day session has completed yet (Phase 8)."}[days >= 30])

	profitable, why := false, "The profit check is not available."
	if m.d.ProfitCheck != nil {
		ok, d, err := m.d.ProfitCheck(ctx)
		if err != nil {
			ok, d = false, "The profit check failed: "+err.Error()
		}
		profitable, why = ok, d
	}
	add("profit_check", "The latest run of 30+ days made money after all costs and beat holding SPY", profitable, why)

	tested := ""
	if kv, err := m.d.Store.Settings(ctx); err == nil {
		tested = kv[KeyKillTested]
	}
	add("kill_switch_tested", "Kill switch engaged and released at least once", tested != "",
		map[bool]string{true: "Last tested " + tested + ".", false: "Engage and release the kill switch once to prove it works."}[tested != ""])
	k, err := m.KillSwitchState(ctx)
	if err != nil {
		return Readiness{}, err
	}
	add("kill_switch_off", "Kill switch released", !k.Engaged, map[bool]string{true: "Engaged: " + k.Reason, false: "Off."}[k.Engaged])

	rs, err := m.ReconcileStatus(ctx)
	if err != nil {
		return Readiness{}, err
	}
	recent := rs.CheckedAt != nil && now.Sub(*rs.CheckedAt) < 10*time.Minute
	clean := recent && !rs.Halted && len(rs.Problems) == 0
	detail := "No reconciliation has run in the last 10 minutes."
	if recent {
		detail = fmt.Sprintf("Last check %s against %s: %d problem(s).", rs.CheckedAt.Format(time.RFC3339), rs.Broker, len(rs.Problems))
		if rs.CleanSince != nil {
			detail += " Clean since " + rs.CleanSince.Format(time.RFC3339) + "."
		}
	}
	add("reconciliation", "Local book reconciles with the broker", clean, detail)

	acct, aerr := m.Account(ctx, m.d.Engine.AccountID(ctx))
	switch {
	case aerr != nil:
		add("broker_account", "Buying power and settlement read from the broker account", false, aerr.Error())
	case acct.Source == "simulator":
		info("broker_account", "Buying power and settlement read from the broker account",
			"Simulator: the local ledger is the account (cash account, T+1 settlement enforced). Paper mode reads Alpaca's account.")
	default:
		add("broker_account", "Buying power and settlement read from the broker account", !acct.Blocked,
			fmt.Sprintf("%s account, multiplier %.0f, buying power %s%s.", acct.Type, acct.Multiplier, acct.BuyingPower,
				map[bool]string{true: "; " + acct.BlockedReason, false: ""}[acct.Blocked]))
	}
	info("day_trading", "Day-trading rules", pdtNote)
	switch st.AccountType {
	case "cash":
		d := "ACCOUNT_TYPE=cash: no borrowing and no intraday margin calls; buys use settled cash only (T+1), so there are no good-faith or free-riding violations."
		if acct.BrokerType != "" {
			d += fmt.Sprintf(" The paper account is %s; it is traded as cash.", acct.BrokerType)
		}
		add("account_type", "Account type chosen (cash recommended for a small account)", true, d)
	case "margin":
		add("account_type", "Account type chosen (cash recommended for a small account)", true,
			"ACCOUNT_TYPE=margin: the broker's buying power applies, including FINRA's intraday margin standard. Leverage is never used by the strategy, but losses beyond cash are possible on a margin account.")
	default:
		add("account_type", "Account type chosen (cash recommended for a small account)", false, "Set ACCOUNT_TYPE to cash or margin.")
	}
	if st.DataFeed == "sip" {
		add("data_feed", "Live prices from the consolidated feed (SIP)", true,
			"ALPACA_DATA_FEED=sip: quotes and trades from every exchange (needs Alpaca's paid market-data plan).")
	} else {
		add("data_feed", "Live prices from the consolidated feed (SIP)", false,
			"ALPACA_DATA_FEED=iex: one exchange's quotes (a few percent of volume), so spreads look wider and quotes go stale more often than the price real orders get. Fine for paper; switch to sip (paid plan) before real money.")
	}
	cfg := m.Config()
	add("order_limits", "Max order notional, price collar and stale-quote guard set", cfg.Validate() == nil,
		fmt.Sprintf("Max order %s, collar %.0f bps, quotes older than %ds rejected.", cfg.MaxOrderNotionalCents, cfg.PriceCollarBps, cfg.MaxQuoteAgeSeconds))
	add("api_token", "API token protects state-changing calls", st.APITokenSet,
		map[bool]string{true: "API_TOKEN is set.", false: "API_TOKEN is empty: state-changing calls are refused."}[st.APITokenSet])
	add("loopback", "Server bound to this computer only", st.Loopback, "APP_HOST should stay 127.0.0.1.")
	phone := m.d.AlertsToPhone != nil && m.d.AlertsToPhone()
	add("alerts", "Alerts reach a phone (ntfy)", phone,
		map[bool]string{true: "ntfy topic configured.", false: "Only desktop alerts. Add an ntfy topic in Settings → Alerts."}[phone])
	add("backups", "Nightly database backups", st.BackupsEnabled, map[bool]string{true: "BACKUP_DIR is set.", false: "BACKUP_DIR is empty."}[st.BackupsEnabled])

	r := Readiness{Items: items, CheckedAt: now}
	for _, it := range items {
		if it.Status != "info" {
			r.Total++
			if it.Status == "met" {
				r.Met++
			}
		}
	}
	r.LiveTradingAllowed = st.LiveBrokerActive && r.Met == r.Total
	if r.LiveTradingAllowed {
		r.Summary = fmt.Sprintf("All %d requirements met. Live trading can be armed by Jason (`make arm-live`); nothing arms it automatically.", r.Total)
	} else {
		r.Summary = fmt.Sprintf("%d of %d requirements met. Live trading cannot be armed until every requirement is met, and only Jason can arm it.", r.Met, r.Total)
	}
	return r, nil
}
