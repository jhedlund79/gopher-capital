package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/alerts"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/reports"
	"github.com/jhedlund79/gopher-capital/backend/internal/settings"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
	"github.com/jhedlund79/gopher-capital/backend/internal/tax"
)

// InsightsStore is the reporting store.
type InsightsStore interface {
	Sessions(ctx context.Context) ([]simulation.Session, error)
	Activity(ctx context.Context, f storage.ActivityFilter) ([]storage.ActivityItem, error)
	Report(ctx context.Context, sessionID, kind, period string) (json.RawMessage, time.Time, bool, error)
	AllTrades(ctx context.Context, accountID string) ([]broker.Trade, error)
	AccountIDForSession(ctx context.Context, sessionID string) (string, error)
}

// InsightsOptions configures sessions, performance, activity, journal,
// reports, settings and export endpoints.
type InsightsOptions struct {
	Store    InsightsStore
	Reports  *reports.Service
	Settings *settings.Manager
	// OnSettingsChanged is called after a successful update (for audit
	// details beyond the generic record). Optional.
	OnSettingsChanged func(ctx context.Context, sections []string)
	// GenerateFinal stores the final report (with the strategy-only
	// baseline) in the background. Optional.
	GenerateFinal func(sessionID string) error
	// Monthly lists the stored monthly reports; SendMonth sends the current
	// month so far through the alerts (D-068). Optional.
	Monthly   func(ctx context.Context) ([]storage.MonthlyReport, error)
	SendMonth func(ctx context.Context) (any, error)
	// Alerts returns recent alerts with id > after.
	Alerts    func(after int64) []alerts.Alert
	TestAlert func(ctx context.Context)
	Backup    func(ctx context.Context) (storage.BackupInfo, error)
	Backups   func() ([]storage.BackupInfo, error)
	// BackupDrill restore-drills the newest backup (optional).
	BackupDrill func(ctx context.Context) (storage.DrillResult, error)
}

func (s *server) registerInsights(mux *http.ServeMux) {
	o := s.o.Insights
	if o == nil {
		return
	}
	if o.Store != nil {
		mux.HandleFunc("GET /api/v1/sessions", s.sessions)
		mux.HandleFunc("GET /api/v1/activity", s.activity)
	}
	if o.Reports != nil {
		mux.HandleFunc("GET /api/v1/performance", s.performance)
		mux.HandleFunc("GET /api/v1/performance/profit-check", s.profitCheck)
		mux.HandleFunc("GET /api/v1/trades/{id}/journal", s.journal)
		mux.HandleFunc("GET /api/v1/reports/daily", s.dailyReports)
		mux.HandleFunc("GET /api/v1/reports/final", s.finalReport)
		mux.HandleFunc("POST /api/v1/reports/final", s.generateFinal)
		if o.Monthly != nil && o.SendMonth != nil {
			mux.HandleFunc("GET /api/v1/reports/monthly", func(w http.ResponseWriter, r *http.Request) {
				list, err := o.Monthly(r.Context())
				if err != nil {
					writeError(w, http.StatusInternalServerError, err.Error())
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"reports": list})
			})
			mux.HandleFunc("POST /api/v1/reports/monthly/send", func(w http.ResponseWriter, r *http.Request) {
				res, err := o.SendMonth(r.Context())
				if err != nil {
					writeError(w, http.StatusConflict, err.Error())
					return
				}
				writeJSON(w, http.StatusOK, res)
			})
		}
		mux.HandleFunc("GET /api/v1/export/{what}", s.export)
	}
	if o.Alerts != nil {
		mux.HandleFunc("GET /api/v1/alerts", s.listAlerts)
		mux.HandleFunc("POST /api/v1/alerts/test", s.testAlert)
	}
	if o.Backup != nil {
		mux.HandleFunc("GET /api/v1/backups", s.listBackups)
		mux.HandleFunc("POST /api/v1/backups", s.runBackup)
		if o.BackupDrill != nil {
			mux.HandleFunc("POST /api/v1/backups/drill", s.runBackupDrill)
		}
	}
	if o.Settings != nil {
		mux.HandleFunc("GET /api/v1/settings", s.getSettings)
		mux.HandleFunc("PUT /api/v1/settings", s.putSettings)
		mux.HandleFunc("POST /api/v1/settings/reset", s.resetSettings)
	}
}

func sessionParam(r *http.Request) (string, error) {
	id := r.URL.Query().Get("session")
	if id == "" {
		return "", nil
	}
	if len(id) > 64 || strings.ContainsAny(id, " /\\'\"") {
		return "", errors.New("invalid session id")
	}
	return id, nil
}

func (s *server) reportErr(w http.ResponseWriter, what string, err error) {
	switch {
	case errors.Is(err, reports.ErrNoSession):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, broker.ErrNotFound):
		writeError(w, http.StatusNotFound, what+" not found")
	default:
		s.o.Logger.Error(what, "err", err)
		writeError(w, http.StatusInternalServerError, "could not load "+what)
	}
}

func (s *server) sessions(w http.ResponseWriter, r *http.Request) {
	ss, err := s.o.Insights.Store.Sessions(r.Context())
	if err != nil {
		s.reportErr(w, "sessions", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": ss})
}

func (s *server) performance(w http.ResponseWriter, r *http.Request) {
	id, err := sessionParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	sess, st, err := s.o.Insights.Reports.Performance(r.Context(), id)
	if err != nil {
		s.reportErr(w, "performance", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": sess, "stats": st})
}

func (s *server) profitCheck(w http.ResponseWriter, r *http.Request) {
	c, err := s.o.Insights.Reports.ProfitCheck(r.Context())
	if err != nil {
		s.reportErr(w, "profit check", err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

var activityCategories = map[string]bool{"system": true, "security": true, "simulation": true, "settings": true, "market": true,
	"scanner": true, "backtest": true, "strategy": true, "risk": true, "order": true, "signal": true, "ai": true, "alert": true, "report": true, "screener": true}

func (s *server) activity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := storage.ActivityFilter{Query: q.Get("q")}
	if len(f.Query) > 100 {
		writeError(w, http.StatusBadRequest, "q is too long")
		return
	}
	if c := q.Get("category"); c != "" {
		for _, cat := range strings.Split(c, ",") {
			if !activityCategories[cat] {
				writeError(w, http.StatusBadRequest, "unknown category "+strconv.Quote(cat))
				return
			}
			f.Categories = append(f.Categories, cat)
		}
	}
	if sym := strings.ToUpper(q.Get("symbol")); sym != "" {
		if !symbolParamRE.MatchString(sym) {
			writeError(w, http.StatusBadRequest, "invalid symbol")
			return
		}
		f.Symbol = sym
	}
	for name, dst := range map[string]*time.Time{"before": &f.Before, "since": &f.Since} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				writeError(w, http.StatusBadRequest, name+" must be RFC 3339")
				return
			}
			*dst = t
		}
	}
	limit, err := limitParam(r, 100, 500)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	f.Limit = limit
	items, err := s.o.Insights.Store.Activity(r.Context(), f)
	if err != nil {
		s.reportErr(w, "activity", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *server) journal(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "invalid trade id")
		return
	}
	j, err := s.o.Insights.Reports.TradeJournal(r.Context(), id)
	if err != nil {
		s.reportErr(w, "trade", err)
		return
	}
	writeJSON(w, http.StatusOK, j)
}

func (s *server) dailyReports(w http.ResponseWriter, r *http.Request) {
	id, err := sessionParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	sess, days, err := s.o.Insights.Reports.DailySummaries(r.Context(), id)
	if err != nil {
		s.reportErr(w, "daily summaries", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": sess, "days": days})
}

// finalReport returns the stored final report when the session has one,
// otherwise an interim report computed now (without the baseline).
func (s *server) finalReport(w http.ResponseWriter, r *http.Request) {
	id, err := sessionParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	f, err := s.o.Insights.Reports.FinalReport(r.Context(), id, false)
	if err != nil {
		s.reportErr(w, "report", err)
		return
	}
	if body, at, ok, err := s.o.Insights.Store.Report(r.Context(), f.Session.ID, "final", ""); err == nil && ok {
		writeJSON(w, http.StatusOK, map[string]any{"stored": true, "stored_at": at, "report": body})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stored": false, "report": f})
}

func (s *server) generateFinal(w http.ResponseWriter, r *http.Request) {
	if s.o.Insights.GenerateFinal == nil {
		writeError(w, http.StatusNotImplemented, "report generation is not available")
		return
	}
	id, err := sessionParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.o.Insights.GenerateFinal(id); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	s.audit(r, "report", "generate_final", map[string]any{"session": id})
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "generating"})
}

// --- settings ---

type settingsResponse struct {
	Values     settings.Values `json:"values"`
	Defaults   settings.Values `json:"defaults"`
	Overridden map[string]bool `json:"overridden"`
	Bounds     settings.Bounds `json:"bounds"`
	AlertKinds []string        `json:"alert_events"`
	// LiveTradingEnabled is shown read-only: it is not a setting.
	LiveTradingEnabled bool   `json:"live_trading_enabled"`
	TradingMode        string `json:"trading_mode"`
}

func (s *server) settingsView() settingsResponse {
	m := s.o.Insights.Settings
	return settingsResponse{Values: m.Get(), Defaults: m.Defaults(), Overridden: m.Overridden(), Bounds: m.Bounds(),
		AlertKinds: settings.AlertEvents, LiveTradingEnabled: s.o.LiveTradingEnabled, TradingMode: s.o.TradingMode}
}

func (s *server) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.settingsView())
}

func (s *server) putSettings(w http.ResponseWriter, r *http.Request) {
	var p settings.Patch
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	before := s.o.Insights.Settings.Get()
	_, changed, err := s.o.Insights.Settings.Update(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	after := s.o.Insights.Settings.Get()
	s.audit(r, "settings", "update", map[string]any{"sections": changed, "before": redact(before), "after": redact(after)})
	if s.o.Insights.OnSettingsChanged != nil {
		s.o.Insights.OnSettingsChanged(r.Context(), changed)
	}
	writeJSON(w, http.StatusOK, s.settingsView())
}

// redact hides the ntfy topic (it works like a password for the channel).
func redact(v settings.Values) settings.Values {
	if v.Alerts.NtfyTopic != "" {
		v.Alerts.NtfyTopic = "***"
	}
	return v
}

func (s *server) resetSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Sections []string `json:"sections"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || len(body.Sections) == 0 {
		writeError(w, http.StatusBadRequest, `body must be {"sections": [...]}`)
		return
	}
	if _, err := s.o.Insights.Settings.Reset(r.Context(), body.Sections); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "settings", "reset", map[string]any{"sections": body.Sections})
	if s.o.Insights.OnSettingsChanged != nil {
		s.o.Insights.OnSettingsChanged(r.Context(), body.Sections)
	}
	writeJSON(w, http.StatusOK, s.settingsView())
}

// --- CSV export ---

func (s *server) export(w http.ResponseWriter, r *http.Request) {
	id, err := sessionParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	var rows [][]string
	var name string
	switch r.PathValue("what") {
	case "trades.csv":
		sess, _, err := s.o.Insights.Reports.Performance(ctx, id)
		if err != nil {
			s.reportErr(w, "trades", err)
			return
		}
		acct, err := s.o.Insights.Store.AccountIDForSession(ctx, sess.ID)
		if err != nil {
			s.reportErr(w, "trades", err)
			return
		}
		trades, err := s.o.Insights.Store.AllTrades(ctx, acct)
		if err != nil {
			s.reportErr(w, "trades", err)
			return
		}
		name = "trades-" + sess.ID + ".csv"
		rows = append(rows, []string{"id", "symbol", "qty", "opened_at", "closed_at", "entry_price", "exit_price",
			"gross_pnl", "fees", "net_pnl", "exit_reason"})
		for _, t := range trades {
			rows = append(rows, []string{strconv.FormatInt(t.ID, 10), t.Symbol, t.Qty.String(),
				t.OpenedAt.UTC().Format(time.RFC3339), t.ClosedAt.UTC().Format(time.RFC3339),
				fmt.Sprintf("%.4f", t.EntryPrice), fmt.Sprintf("%.4f", t.ExitPrice),
				dollars(t.GrossPnL), dollars(t.Fees), dollars(t.NetPnL), t.ExitReason})
		}
	case "daily.csv":
		sess, days, err := s.o.Insights.Reports.DailySummaries(ctx, id)
		if err != nil {
			s.reportErr(w, "daily summaries", err)
			return
		}
		name = "daily-" + sess.ID + ".csv"
		rows = append(rows, []string{"date", "start_equity", "end_equity", "pnl", "return_pct", "trades", "wins", "losses",
			"fees", "signals", "ai_vetoes", "risk_rejections", "halted"})
		for i := len(days) - 1; i >= 0; i-- {
			d := days[i]
			rows = append(rows, []string{d.Date, dollars(d.Day.StartEquity), dollars(d.Day.EndEquity), dollars(d.Day.PnL),
				strconv.FormatFloat(d.Day.ReturnPct, 'f', 2, 64), strconv.Itoa(d.Day.Trades), strconv.Itoa(d.Day.Wins),
				strconv.Itoa(d.Day.Losses), dollars(d.Day.Fees), strconv.Itoa(d.Signals), strconv.Itoa(d.AIVetoes),
				strconv.Itoa(d.RiskRejects), strconv.FormatBool(d.Halted)})
		}
	case "tax.csv":
		year := time.Now().Year()
		if v := r.URL.Query().Get("year"); v != "" {
			y, err := strconv.Atoi(v)
			if err != nil || y < 2000 || y > 2100 {
				writeError(w, http.StatusBadRequest, "year must be a four-digit year")
				return
			}
			year = y
		}
		sess, _, err := s.o.Insights.Reports.Performance(ctx, id)
		if err != nil {
			s.reportErr(w, "trades", err)
			return
		}
		acct, err := s.o.Insights.Store.AccountIDForSession(ctx, sess.ID)
		if err != nil {
			s.reportErr(w, "trades", err)
			return
		}
		trades, err := s.o.Insights.Store.AllTrades(ctx, acct)
		if err != nil {
			s.reportErr(w, "trades", err)
			return
		}
		loc, _ := time.LoadLocation("America/New_York")
		list, sum := tax.Report(trades, year, loc)
		name = fmt.Sprintf("tax-%d-%s.csv", year, sess.ID)
		rows = append(rows, []string{"description", "date_acquired", "date_sold", "proceeds", "cost_basis", "code",
			"adjustment", "gain_or_loss", "term", "trade_id", "wash_replacement_trade_ids"})
		for _, t := range list {
			code, adj := "", ""
			if t.WashDisallowed > 0 {
				code, adj = "W", dollars(t.WashDisallowed)
			}
			term := "short"
			if t.LongTerm {
				term = "long"
			}
			ids := make([]string, len(t.WashTradeIDs))
			for i, x := range t.WashTradeIDs {
				ids[i] = strconv.FormatInt(x, 10)
			}
			rows = append(rows, []string{t.Qty.String() + " sh " + t.Symbol, t.Acquired.In(loc).Format("01/02/2006"),
				t.Sold.In(loc).Format("01/02/2006"), dollars(t.Proceeds), dollars(t.Basis), code, adj,
				dollars(t.AdjustedGain()), term, strconv.FormatInt(t.TradeID, 10), strings.Join(ids, " ")})
		}
		rows = append(rows, []string{fmt.Sprintf("TOTAL %d sales", sum.Sales), "", "", dollars(sum.Proceeds), dollars(sum.Basis), "",
			dollars(sum.WashDisallowed), dollars(sum.ShortTermGain + sum.LongTermGain), "", "", ""})
		rows = append(rows, []string{"Estimate for reconciling with the broker's 1099-B; wash sales are approximate. Not tax advice. Simulated sessions have no tax effect."})
	case "activity.csv":
		items, err := s.o.Insights.Store.Activity(ctx, storage.ActivityFilter{Limit: 1000})
		if err != nil {
			s.reportErr(w, "activity", err)
			return
		}
		name = "activity.csv"
		rows = append(rows, []string{"time", "category", "action", "symbol", "severity", "summary"})
		for _, it := range items {
			rows = append(rows, []string{it.Time.UTC().Format(time.RFC3339Nano), it.Category, it.Action, it.Symbol, it.Severity, it.Summary})
		}
	default:
		writeError(w, http.StatusNotFound, "unknown export (trades.csv, daily.csv, tax.csv, activity.csv)")
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	cw := csv.NewWriter(w)
	for _, row := range rows {
		for i, c := range row { // neutralise spreadsheet formula injection
			if c != "" && strings.ContainsRune("=+-@", rune(c[0])) && !isNumber(c) {
				row[i] = "'" + c
			}
		}
		_ = cw.Write(row)
	}
	cw.Flush()
}

func dollars(c money.Cents) string { return strconv.FormatFloat(c.Dollars(), 'f', 2, 64) }

func isNumber(s string) bool {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "-"), "$")
	s = strings.ReplaceAll(s, ",", "")
	_, err := strconv.ParseFloat(strings.TrimPrefix(s, "$"), 64)
	return err == nil
}

// --- alerts and backups ---

func (s *server) listAlerts(w http.ResponseWriter, r *http.Request) {
	var after int64
	if v := r.URL.Query().Get("after"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "after must be a non-negative integer")
			return
		}
		after = n
	}
	writeJSON(w, http.StatusOK, map[string]any{"alerts": s.o.Insights.Alerts(after)})
}

func (s *server) testAlert(w http.ResponseWriter, r *http.Request) {
	if s.o.Insights.TestAlert != nil {
		s.o.Insights.TestAlert(r.Context())
	}
	writeJSON(w, http.StatusOK, map[string]any{"alerts": s.o.Insights.Alerts(0)})
}

func (s *server) listBackups(w http.ResponseWriter, r *http.Request) {
	list, err := s.o.Insights.Backups()
	if err != nil {
		s.reportErr(w, "backups", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"backups": list})
}

func (s *server) runBackupDrill(w http.ResponseWriter, r *http.Request) {
	d, err := s.o.Insights.BackupDrill(r.Context())
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *server) runBackup(w http.ResponseWriter, r *http.Request) {
	b, err := s.o.Insights.Backup(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"backup": b})
}
