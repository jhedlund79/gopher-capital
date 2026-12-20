package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/events"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/settings"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

// Live updates: components publish small typed events on the in-process
// bus and GET /api/v1/events/stream relays them to the dashboard, which
// then refreshes the affected (polled) endpoints at once. Payloads carry
// identifiers and headline numbers only, never credentials or settings
// values.

const (
	liveMaxSubscribers = 16
	liveBuffer         = 64
	livePumpInterval   = 5 * time.Second
)

func (a *App) buildLive() {
	a.bus = events.New(liveMaxSubscribers, liveBuffer)
	a.liveKick = make(chan struct{}, 1)
}

// kickLive asks the live pump to look for new fills, trades and risk
// events now (non-blocking; coalesces).
func (a *App) kickLive() {
	select {
	case a.liveKick <- struct{}{}:
	default:
	}
}

func (a *App) publishSync(r market.SyncReport) {
	failed := 0
	for _, b := range r.Bars {
		if b.Error != "" {
			failed++
		}
	}
	a.bus.Publish(events.MarketSync, map[string]any{"ok": r.OK, "finished_at": r.FinishedAt, "symbols": len(r.Bars), "failed": failed})
}

func (a *App) publishSignal(sig strategy.Signal, status, reason string) {
	a.bus.Publish(events.Signal, map[string]any{"uid": sig.UID, "symbol": sig.Symbol, "action": sig.Action,
		"price": sig.Price, "status": status, "reason": clipText(reason, 200)})
	a.kickLive()
}

func (a *App) publishSettings(old, cur settings.Values) {
	var changed []string
	for _, sec := range settings.Sections {
		if !sameJSON(section(old, sec), section(cur, sec)) {
			changed = append(changed, sec)
		}
	}
	if len(changed) > 0 {
		a.bus.Publish(events.SettingsChanged, map[string]any{"sections": changed})
	}
}

func section(v settings.Values, sec string) any {
	switch sec {
	case "symbols":
		return v.Symbols
	case "risk":
		return v.Risk
	case "ai":
		return v.AI
	case "alerts":
		return v.Alerts
	}
	return nil
}

func sameJSON(x, y any) bool {
	bx, _ := json.Marshal(x)
	by, _ := json.Marshal(y)
	return string(bx) == string(by)
}

// livePump publishes new fills, closed trades, risk and session events as
// soon as they are stored: right after a signal or simulation tick (kick)
// and at least every few seconds.
func (a *App) livePump(ctx context.Context) {
	ins := a.db.Insights()
	lastRisk, lastTrade, lastFill, err := ins.MaxIDs(ctx)
	if err != nil {
		a.log.Warn("live events", "err", err)
	}
	t := time.NewTicker(livePumpInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-a.liveKick:
		}
		if a.bus.Subscribers() == 0 {
			// Nobody listening: just move the cursors forward.
			if r, tr, f, err := ins.MaxIDs(ctx); err == nil {
				lastRisk, lastTrade, lastFill = r, tr, f
			}
			continue
		}
		if fs, err := ins.EntryFillsAfter(ctx, lastFill); err == nil {
			for _, f := range fs {
				a.bus.Publish(events.Fill, map[string]any{"id": f.ID, "symbol": f.Symbol, "side": f.Side,
					"qty": f.Qty.String(), "price_cents": f.Price, "filled_at": f.FilledAt})
			}
		}
		if _, _, mf, err := ins.MaxIDs(ctx); err == nil && mf > lastFill {
			lastFill = mf
		}
		if ts, err := ins.TradesAfter(ctx, lastTrade); err == nil {
			for _, tr := range ts {
				lastTrade = tr.ID
				a.bus.Publish(events.TradeClosed, map[string]any{"id": tr.ID, "symbol": tr.Symbol, "qty": tr.Qty.String(),
					"net_pnl_cents": tr.NetPnL, "exit_reason": tr.ExitReason, "closed_at": tr.ClosedAt})
			}
		}
		if evs, err := ins.RiskEventsAfter(ctx, lastRisk); err == nil {
			for _, e := range evs {
				lastRisk = e.ID
				a.bus.Publish(events.Risk, map[string]any{"id": e.ID, "kind": e.Kind, "symbol": e.Symbol,
					"blocking": e.Blocking, "message": clipText(e.Message, 200)})
				if st, ok := strings.CutPrefix(e.Kind, "session_"); ok {
					a.bus.Publish(events.Session, map[string]any{"status": st, "session_id": e.SessionID})
				}
			}
		}
	}
}

func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
