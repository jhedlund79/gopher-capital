package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/ai"
	"github.com/jhedlund79/microtrader-ai/backend/internal/backtest"
	"github.com/jhedlund79/microtrader-ai/backend/internal/profiles"
	"github.com/jhedlund79/microtrader-ai/backend/internal/settings"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

// Risk-appetite profiles (internal/profiles) wired into settings, the
// strategy manager and backtests.

// backtestVariant applies a risk profile to a backtest configuration.
func (a *App) backtestVariant(base backtest.Config, name string) (backtest.Config, string, error) {
	if name == "" || name == backtest.VariantCurrent {
		return base, "Current settings", nil
	}
	switch name { // the current settings with one protection rule switched on
	case backtest.VariantRisingStop:
		base.Limits.RisingStop = true
		return base, "Current + rising stop", nil
	case backtest.VariantLimitSimilar:
		base.Limits.LimitSimilar = true
		return base, "Current + similar-stock limit", nil
	}
	p, ok := profiles.Get(name)
	if !ok {
		return backtest.Config{}, "", fmt.Errorf("unknown profile %q (choose conservative, balanced, aggressive or current)", name)
	}
	st, err := strategy.NewMomentum(p.Params)
	if err != nil {
		return backtest.Config{}, "", fmt.Errorf("profile %s: %w", name, err)
	}
	base.Strategy = st
	// Profiles tune the momentum strategy; other strategies keep their
	// current parameters.
	strats := make([]strategy.Strategy, len(base.Strategies))
	for i, s := range base.Strategies {
		strats[i] = s
		if s.ID() == st.ID() {
			strats[i] = st
		}
	}
	base.Strategies = strats
	base.Limits = p.Risk.Apply(base.Limits)
	return base, p.Name, nil
}

// storedAIVerdicts returns the stored local-AI reviews of signals made
// between from and to, judged as gate mode would judge them (a confident
// BUY allows the entry; anything else, including an invalid response,
// vetoes it). It reads the database only and never calls a model.
func (a *App) storedAIVerdicts(ctx context.Context, from, to time.Time) (map[string]backtest.AIVerdict, error) {
	list, err := a.db.AI().AnalysesSince(ctx, from.Add(-24*time.Hour), 100_000)
	if err != nil {
		return nil, err
	}
	minConf := a.settings.Get().AI.MinConfidence
	out := map[string]backtest.AIVerdict{}
	for _, an := range list {
		if an.SignalUID == "" || an.CreatedAt.After(to) {
			continue
		}
		out[an.SignalUID] = aiVerdict(an, minConf) // ascending order: the latest review wins
	}
	return out, nil
}

func aiVerdict(an ai.Analysis, minConf float64) backtest.AIVerdict {
	r := an.Recommendation
	switch {
	case !an.Valid || r == nil:
		return backtest.AIVerdict{Reason: "invalid stored response"}
	case r.Action != ai.ActionBuy:
		return backtest.AIVerdict{Reason: fmt.Sprintf("AI recommended %s (%.2f)", r.Action, r.Confidence)}
	case r.Confidence < minConf:
		return backtest.AIVerdict{Reason: fmt.Sprintf("AI BUY confidence %.2f below %.2f", r.Confidence, minConf)}
	}
	return backtest.AIVerdict{Allowed: true, Reason: fmt.Sprintf("AI BUY %.2f", r.Confidence)}
}

// currentProfileValues returns the live risk settings and strategy params.
func (a *App) currentProfileValues() (settings.Risk, strategy.MomentumParams) {
	p, _ := a.strats.Current().Params().(strategy.MomentumParams)
	return a.settings.Get().Risk, p
}

// applyProfile sets the risk limits and strategy parameters of a profile.
// Parameters are applied first; if the risk limits are then refused, the
// previous parameters are restored so the two halves never diverge.
func (a *App) applyProfile(ctx context.Context, p profiles.Profile) error {
	if err := p.Validate(a.settings.Bounds()); err != nil {
		return err
	}
	_, prev := a.currentProfileValues()
	if _, err := a.strats.UpdateParams(ctx, strategy.MomentumID, p.ParamsJSON()); err != nil {
		return fmt.Errorf("strategy parameters: %w", err)
	}
	r := p.Risk
	if _, _, err := a.settings.Update(ctx, settings.Patch{Risk: &r}); err != nil {
		_, rbErr := a.strats.UpdateParams(ctx, strategy.MomentumID, strategy.ParamsToJSON(prev))
		return errors.Join(fmt.Errorf("risk limits: %w", err), rbErr)
	}
	a.log.Info("risk profile applied", "profile", p.ID)
	return nil
}

// Comparison persistence (backtest.CompareStore).

func (b backtestStore) SaveComparison(ctx context.Context, c backtest.Comparison) error {
	sum, err := json.Marshal(c.Summary())
	if err != nil {
		return err
	}
	full, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return b.s.SaveComparison(ctx, storage.ComparisonRecord{ID: c.ID, Name: c.Name, CreatedAt: c.CreatedAt,
		From: c.Request.From, To: c.Request.To, Summary: sum, Result: full})
}

func (b backtestStore) ListComparisons(ctx context.Context, limit int) ([]json.RawMessage, error) {
	return b.s.ListComparisons(ctx, limit)
}

func (b backtestStore) GetComparison(ctx context.Context, id string) (json.RawMessage, error) {
	r, err := b.s.GetComparison(ctx, id)
	if errors.Is(err, storage.ErrBacktestNotFound) {
		return nil, backtest.ErrNotFound
	}
	return r, err
}
