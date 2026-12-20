package app

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/ai"
	"github.com/jhedlund79/microtrader-ai/backend/internal/api"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/webui"
)

// withFrontend serves the built dashboard next to the API when FRONTEND_DIR
// is set (single-process production mode, used by the launchd agent).
func (a *App) withFrontend(h http.Handler) (http.Handler, error) {
	if a.cfg.FrontendDir == "" {
		return h, nil
	}
	w, err := webui.Handler(a.cfg.FrontendDir, h)
	if err != nil {
		return nil, err
	}
	a.log.Info("serving dashboard", "dir", a.cfg.FrontendDir)
	return w, nil
}

// setupFacts is everything the first-run checks look at. It holds no
// secret values, only whether they are present.
type setupFacts struct {
	AlpacaKeys      bool
	MarketErr       error // nil = reachable; only meaningful with AlpacaKeys
	CalendarThrough string
	CalendarOK      bool
	APIToken        bool
	AIMode          ai.Mode
	Model           string
	OllamaErr       error // nil = reachable
	Installed       []string
	Symbols         []string
	SymbolsCustom   bool
	AlertsDesktop   bool
	AlertsPhone     bool
}

// setupCheck gathers the facts (probing Alpaca and Ollama in parallel, each
// with a short timeout) and turns them into steps.
func (a *App) setupCheck(ctx context.Context) []api.SetupStep {
	f := setupFacts{AlpacaKeys: a.cfg.AlpacaConfigured(), APIToken: a.cfg.APIToken != ""}
	rt := a.analyzer.GetRuntime()
	f.AIMode, f.Model = rt.Mode, rt.Model
	v := a.settings.Get()
	f.Symbols, f.SymbolsCustom = v.Symbols, a.settings.Overridden()["symbols"]
	f.AlertsDesktop, f.AlertsPhone = v.Alerts.Desktop, v.Alerts.NtfyTopic != ""

	var wg sync.WaitGroup
	if f.AlpacaKeys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, 6*time.Second)
			defer cancel()
			f.MarketErr = a.market.Probe(c)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		models, err := a.analyzer.Models(c)
		f.OllamaErr = err
		for _, m := range models {
			f.Installed = append(f.Installed, m.Name)
		}
	}()
	if cal, err := a.market.CachedCalendar(ctx); err == nil {
		now := time.Now()
		f.CalendarOK = cal.Covers(market.ExchangeDate(now)) && cal.Covers(market.ExchangeDate(now.AddDate(0, 0, 7)))
		f.CalendarThrough = cal.CoveredTo
	}
	wg.Wait()
	return setupSteps(f)
}

func setupSteps(f setupFacts) []api.SetupStep {
	aiOn := f.AIMode != ai.ModeOff
	steps := []api.SetupStep{
		{ID: "api_token", Title: "API token", Required: true, OK: f.APIToken},
		{ID: "alpaca_keys", Title: "Alpaca paper keys", Required: true, OK: f.AlpacaKeys},
		{ID: "market_data", Title: "Market data reachable", Required: true},
		{ID: "calendar", Title: "Trading calendar synced", Required: true, OK: f.CalendarOK},
		{ID: "ollama", Title: "Ollama running", Required: aiOn, OK: f.OllamaErr == nil},
		{ID: "ai_model", Title: "AI model installed", Required: aiOn},
		{ID: "watchlist", Title: "Watchlist", Required: true, OK: len(f.Symbols) > 0},
		{ID: "alerts", Title: "Alerts", OK: f.AlertsDesktop || f.AlertsPhone},
	}
	set := func(id string, fn func(*api.SetupStep)) {
		for i := range steps {
			if steps[i].ID == id {
				fn(&steps[i])
			}
		}
	}
	set("api_token", func(s *api.SetupStep) {
		s.Message = pick(s.OK, "API_TOKEN is set; the dashboard can control the simulation.",
			"API_TOKEN is empty, so starting or changing anything is refused.")
	})
	set("alpaca_keys", func(s *api.SetupStep) {
		s.Message = pick(s.OK, "Alpaca keys are set in .env.", "ALPACA_API_KEY and ALPACA_SECRET_KEY are not set.")
	})
	set("market_data", func(s *api.SetupStep) {
		switch {
		case !f.AlpacaKeys:
			s.Skipped, s.Message = true, "Needs Alpaca keys first."
		case f.MarketErr == nil:
			s.OK, s.Message = true, "Alpaca answered a quote request."
		default:
			s.Message = "Alpaca did not answer: " + short(f.MarketErr)
		}
	})
	set("calendar", func(s *api.SetupStep) {
		switch {
		case s.OK:
			s.Message = "Market sessions stored through " + f.CalendarThrough + "."
		case f.CalendarThrough != "":
			s.Message = "Stored sessions end " + f.CalendarThrough + "; sync to refresh them."
		default:
			s.Message = "No market sessions stored yet."
		}
	})
	set("ollama", func(s *api.SetupStep) {
		if s.OK {
			s.Message = fmt.Sprintf("Ollama answered with %d installed model(s).", len(f.Installed))
		} else {
			s.Message = "Ollama is not reachable: " + short(f.OllamaErr)
		}
	})
	set("ai_model", func(s *api.SetupStep) {
		switch {
		case f.Model == "":
			s.Message = "No model chosen (OLLAMA_MODEL is empty), so AI review is off."
		case f.OllamaErr != nil:
			s.Skipped, s.Message = true, "Needs Ollama running first."
		case hasModel(f.Installed, f.Model):
			s.OK, s.Message = true, "Model "+f.Model+" is installed."
		default:
			s.Message = "Model " + f.Model + " is not installed."
		}
	})
	set("watchlist", func(s *api.SetupStep) {
		switch {
		case !s.OK:
			s.Message = "No symbols to scan."
		case f.SymbolsCustom:
			s.Message = fmt.Sprintf("%d symbols chosen in Settings.", len(f.Symbols))
		default:
			s.Message = fmt.Sprintf("%d symbols (the default list); review them in Settings.", len(f.Symbols))
		}
	})
	set("alerts", func(s *api.SetupStep) {
		var on []string
		if f.AlertsDesktop {
			on = append(on, "desktop notifications")
		}
		if f.AlertsPhone {
			on = append(on, "phone push (ntfy)")
		}
		s.Message = pick(s.OK, "On: "+strings.Join(on, " and ")+".", "No alert channel is on.")
	})
	return steps
}

func hasModel(installed []string, model string) bool {
	for _, m := range installed {
		if m == model || strings.TrimSuffix(m, ":latest") == model || m == model+":latest" {
			return true
		}
	}
	return false
}

func pick(ok bool, yes, no string) string {
	if ok {
		return yes
	}
	return no
}

// short keeps error text brief for the dashboard. Errors from these clients
// carry URLs and status codes, never credentials.
func short(err error) string {
	if err == nil {
		return "unknown error"
	}
	s := err.Error()
	if len(s) > 160 {
		s = s[:157] + "..."
	}
	return s
}
