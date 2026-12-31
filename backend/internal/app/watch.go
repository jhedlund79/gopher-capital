package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/alerts"
	"github.com/jhedlund79/gopher-capital/backend/internal/events"
	"github.com/jhedlund79/gopher-capital/backend/internal/imessage"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
)

func (a *App) buildAlerts() {
	if a.cfg.IMessageTo != "" {
		if s, err := imessage.New(a.cfg.IMessageTo); err != nil {
			a.log.Error("iMessage", "err", err)
		} else {
			a.messages = s
		}
	}
	a.alerts = alerts.New(a.settings.Get().Alerts, a.log.With("component", "alerts"), func(ctx context.Context, al alerts.Alert) {
		b, _ := json.Marshal(map[string]any{"kind": al.Kind, "title": al.Title, "body": al.Body, "channels": al.Channels})
		_ = a.db.RecordAudit(ctx, storage.AuditEvent{Category: "alert", Action: al.Kind, Details: string(b)})
		a.bus.Publish(events.Alert, map[string]any{"id": al.ID, "kind": al.Kind, "title": al.Title, "priority": al.Priority})
	})
}

// watchLoop turns new risk events, fills and trades into alerts, watches
// data freshness and the local AI runtime, and takes the nightly backup.
func (a *App) watchLoop(ctx context.Context) {
	ins := a.db.Insights()
	lastRisk, lastTrade, lastFill, err := ins.MaxIDs(ctx)
	if err != nil {
		a.log.Error("alert watcher", "err", err)
	}
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	var lastAICheck, lastBackupDay string
	var aiDown bool
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if evs, err := ins.RiskEventsAfter(ctx, lastRisk); err == nil {
			for _, e := range evs {
				lastRisk = e.ID
				a.riskAlert(ctx, e.Kind, e.Symbol, e.Message)
			}
		}
		if fs, err := ins.EntryFillsAfter(ctx, lastFill); err == nil {
			for _, f := range fs {
				a.alerts.Send(ctx, "trade", "Bought "+f.Symbol, fmt.Sprintf("%s %s at %s", f.Qty, f.Symbol, f.Price))
			}
		}
		if _, _, mf, err := ins.MaxIDs(ctx); err == nil {
			lastFill = mf
		}
		if ts, err := ins.TradesAfter(ctx, lastTrade); err == nil {
			for _, tr := range ts {
				lastTrade = tr.ID
				verb := "Closed"
				a.alerts.Send(ctx, "trade", fmt.Sprintf("%s %s %s", verb, tr.Symbol, signed(tr.NetPnL.String())),
					fmt.Sprintf("%s %s %.2f → %.2f (%s)", tr.Qty, tr.Symbol, tr.EntryPrice, tr.ExitPrice, strings.ReplaceAll(tr.ExitReason, "_", " ")))
			}
		}

		now := time.Now()
		open := false
		var sess market.Session
		cal, calErr := a.market.CachedCalendar(ctx)
		if calErr == nil {
			sess, open = cal.SessionAt(now)
		}
		// Stale data while the market is open and polling is on.
		if open && a.poller != nil {
			if r := a.poller.Last(); r != nil {
				if age := syncAge(r.FinishedAt, now, sess); age > a.staleAfter() {
					a.alerts.Send(ctx, "data_stale", "Market data is stale",
						fmt.Sprintf("Last sync %s ago. Entries are blocked until fresh quotes arrive.", age.Round(time.Minute)))
				} else if !r.OK {
					a.alerts.Send(ctx, "data_stale", "Market data sync is failing",
						"The last Alpaca sync had errors. Check the market data card in Settings → System.")
				}
			}
		}
		// Local AI health every 5 minutes during the session.
		if open && a.analyzer.Enabled() {
			slot := now.Truncate(5 * time.Minute).Format(time.RFC3339)
			if slot != lastAICheck {
				lastAICheck = slot
				cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				models, err := a.analyzer.Models(cctx)
				cancel()
				down := err != nil
				if !down {
					down = true
					for _, m := range models {
						if m.Name == a.analyzer.Model() {
							down = false
						}
					}
				}
				if down && !aiDown {
					msg := "Model " + a.analyzer.Model() + " is not installed in Ollama."
					if err != nil {
						msg = "Ollama is not reachable. Is it running? (brew services start ollama)"
					}
					if a.analyzer.Mode() == "gate" {
						msg += " In gate mode every new entry is blocked until it is back."
					}
					a.alerts.Send(ctx, "ai_down", "Local AI unavailable", msg)
				}
				aiDown = down
			}
		}
		// Nightly backup 30 minutes after the close.
		if calErr == nil && a.cfg.BackupDir != "" {
			if prev, ok := cal.Previous(now); ok && now.After(prev.Close.Add(30*time.Minute)) {
				day := market.ExchangeDate(prev.Close)
				if day != lastBackupDay {
					lastBackupDay = day
					if list, _ := storage.ListBackups(a.cfg.BackupDir); len(list) == 0 || list[0].CreatedAt.Before(prev.Close) {
						if _, err := a.Backup(ctx); err != nil {
							a.alerts.Send(ctx, "health", "Backup failed", err.Error())
						}
					}
				}
			}
		}
	}
}

// syncAge is how long market data has been overdue while the session is open.
// The poller rests while the market is closed, so time before the open does
// not count: otherwise the first check of every day finds old data.
func syncAge(finishedAt, now time.Time, s market.Session) time.Duration {
	if finishedAt.Before(s.Open) {
		return now.Sub(s.Open)
	}
	return now.Sub(finishedAt)
}

// staleAfter is the syncAge at which market data counts as stale: three
// missed syncs and a minute.
func (a *App) staleAfter() time.Duration {
	return 3*time.Duration(a.cfg.MarketSyncInterval)*time.Second + time.Minute
}

// Backup copies the database into BACKUP_DIR now.
func (a *App) Backup(ctx context.Context) (storage.BackupInfo, error) {
	if a.cfg.BackupDir == "" {
		return storage.BackupInfo{}, fmt.Errorf("backups are disabled (BACKUP_DIR is empty)")
	}
	b, err := a.db.Backup(ctx, a.cfg.BackupDir, a.cfg.BackupKeep, time.Now())
	if err != nil {
		return b, err
	}
	a.audit(ctx, "backup", map[string]any{"file": b.Name, "bytes": b.SizeBytes})
	a.afterBackup(ctx, b)
	return b, nil
}

func (a *App) riskAlert(ctx context.Context, kind, symbol, msg string) {
	switch kind {
	case "daily_loss_halt":
		a.alerts.Send(ctx, "risk_halt", "Trading halted for today", msg)
	case "emergency_stop":
		a.alerts.Send(ctx, "emergency", "Emergency stop", msg)
	case "reconcile_mismatch", "restart_recovery":
		a.alerts.Send(ctx, "health", "Recovered after restart", msg)
	case "session_started", "session_completed", "session_aborted", "session_paused", "session_resumed":
		a.alerts.Send(ctx, "session", "Simulation "+strings.TrimPrefix(kind, "session_"), msg)
	}
}

func signed(s string) string {
	if strings.HasPrefix(s, "-") {
		return "−" + s[1:]
	}
	return "+" + s
}
