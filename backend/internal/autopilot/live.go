package autopilot

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/candidates"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/tuner"
)

// Rules that make the autopilot fit for real money (D-047):
//
//   - Drift cap: every parameter stays within MaxDriftPct of its range from
//     an anchor (the settings a person last accepted), however many small
//     steps the autopilot takes.
//   - Holdout budget: every out-of-sample replay "peeks" at the held-out
//     sessions. After HoldoutBudget peeks on (nearly) the same holdout, the
//     autopilot stops promoting until the holdout has rolled forward by a
//     fifth, because a winner found by many peeks is likely luck.
//   - Consistency: the held-out sessions are cut into ConsistencyBlocks
//     blocks; the candidate may trail the current settings in at most one.
//   - Approval: with RequireApproval (always on when real money is at
//     stake), a winner is stored as a proposal and changes nothing until a
//     person approves it. Proposals expire after ProposalTTL.

// StatusProposed marks a promotion waiting for approval; StatusDismissed
// one a person declined; StatusExpired one nobody approved in time.
const (
	StatusProposed  = "proposed"
	StatusDismissed = "dismissed"
	StatusExpired   = "expired"
	// ProposalTTL is how long a proposal can be approved.
	ProposalTTL = 72 * time.Hour
)

const (
	stateHoldout     = "holdout"
	stateAnchorPfx   = "anchor."
	holdoutRollShare = 5 // the holdout counts as fresh after moving by 1/5 of its length
)

// normalizeLive fills the real-money settings for settings stored before
// they existed.
func normalizeLive(s *Settings) {
	if s.MaxDriftPct == 0 {
		s.MaxDriftPct = 50
	}
	if s.HoldoutBudget == 0 {
		s.HoldoutBudget = 40
	}
}

func (s Settings) validateLive() []error {
	var errs []error
	if s.MaxDriftPct < 10 || s.MaxDriftPct > 100 {
		errs = append(errs, fmt.Errorf("max_drift_pct must be between 10 and 100"))
	}
	if s.HoldoutBudget < 5 || s.HoldoutBudget > 500 {
		errs = append(errs, fmt.Errorf("holdout_budget must be between 5 and 500"))
	}
	if s.ConsistencyBlocks != 0 && (s.ConsistencyBlocks < 2 || s.ConsistencyBlocks > 5) {
		errs = append(errs, fmt.Errorf("consistency_blocks must be 0 (off) or between 2 and 5"))
	}
	return errs
}

// approvalRequired reports whether promotions need a person.
func (a *Autopilot) approvalRequired(s Settings) bool {
	return s.RequireApproval || (a.cfg.RealMoney != nil && a.cfg.RealMoney())
}

// --- drift cap ---

// anchor returns the strategy's anchor parameters, setting it to the
// current parameters the first time.
func (a *Autopilot) anchor(ctx context.Context, strategyID string) (map[string]any, error) {
	raw, ok, err := a.cfg.Store.State(ctx, stateAnchorPfx+strategyID)
	if err != nil {
		return nil, err
	}
	if ok {
		var m map[string]any
		if err := json.Unmarshal([]byte(raw), &m); err == nil {
			return m, nil
		}
	}
	cur := a.snapshotParams(ctx, strategyID)
	if len(cur) == 0 {
		return nil, nil
	}
	b, _ := json.Marshal(cur)
	return cur, a.cfg.Store.PutState(ctx, stateAnchorPfx+strategyID, string(b))
}

// Reanchor makes the current parameters of every tunable strategy the new
// anchor (a person accepts them as the reference).
func (a *Autopilot) Reanchor(ctx context.Context, strategyIDs []string) error {
	for _, id := range strategyIDs {
		cur := a.snapshotParams(ctx, id)
		if len(cur) == 0 {
			continue
		}
		b, _ := json.Marshal(cur)
		if err := a.cfg.Store.PutState(ctx, stateAnchorPfx+id, string(b)); err != nil {
			return err
		}
	}
	a.audit(ctx, "reanchored", map[string]any{"reason": "current strategy settings accepted as the drift anchor", "strategies": strategyIDs})
	return nil
}

// Anchors returns the stored anchors (dashboard).
func (a *Autopilot) Anchors(ctx context.Context) map[string]map[string]any {
	out := map[string]map[string]any{}
	for id := range tuner.AllBounds() {
		raw, ok, err := a.cfg.Store.State(ctx, stateAnchorPfx+id)
		if err != nil || !ok {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(raw), &m) == nil {
			out[id] = m
		}
	}
	return out
}

// checkDrift rejects a parameter candidate that would move any parameter
// further than MaxDriftPct of its range from the anchor.
func (a *Autopilot) checkDrift(ctx context.Context, s Settings, c candidates.Candidate) error {
	if c.Kind != candidates.KindParams {
		return nil
	}
	bounds := tuner.Bounds(c.StrategyID)
	if len(bounds) == 0 {
		return nil
	}
	anc, err := a.anchor(ctx, c.StrategyID)
	if err != nil || anc == nil {
		return err
	}
	var bad []string
	for k, v := range c.Params {
		bd, ok := bounds[k]
		if !ok || bd.Span() <= 0 {
			continue
		}
		nv, ok1 := tuner.Number(v)
		av, ok2 := tuner.Number(anc[k])
		if !ok1 || !ok2 {
			continue
		}
		if moved := math.Abs(nv-av) / bd.Span() * 100; moved > s.MaxDriftPct+1e-9 {
			bad = append(bad, fmt.Sprintf("%s would be %.0f%% of its range from the anchor %v (max %.0f%%)", k, moved, av, s.MaxDriftPct))
		}
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		return fmt.Errorf("drift cap: %s", strings.Join(bad, "; "))
	}
	return nil
}

// --- holdout budget ---

// HoldoutState counts out-of-sample replays on one holdout.
type HoldoutState struct {
	OutFrom     string `json:"out_from"`
	OutSessions int    `json:"out_sessions"`
	Peeks       int    `json:"peeks"`
}

// holdout loads the budget for the split, resetting it once the holdout
// has rolled forward by at least a fifth of its length (counted in stored
// trading sessions).
func (a *Autopilot) holdout(ctx context.Context, sp *Split) (HoldoutState, error) {
	var h HoldoutState
	raw, ok, err := a.cfg.Store.State(ctx, stateHoldout)
	if err != nil {
		return h, err
	}
	if ok {
		_ = json.Unmarshal([]byte(raw), &h)
	}
	moved := 0
	for _, d := range sp.dates {
		if d >= h.OutFrom && d < sp.OutFrom {
			moved++
		}
	}
	if h.OutFrom == "" || sp.OutFrom < h.OutFrom || moved*holdoutRollShare >= max(1, h.OutSessions) {
		h = HoldoutState{OutFrom: sp.OutFrom, OutSessions: sp.OutSessions}
	}
	return h, nil
}

func (a *Autopilot) saveHoldout(ctx context.Context, h HoldoutState) error {
	b, _ := json.Marshal(h)
	return a.cfg.Store.PutState(ctx, stateHoldout, string(b))
}

// HoldoutStatus returns the stored holdout budget (dashboard).
func (a *Autopilot) HoldoutStatus(ctx context.Context) *HoldoutState {
	raw, ok, err := a.cfg.Store.State(ctx, stateHoldout)
	if err != nil || !ok {
		return nil
	}
	var h HoldoutState
	if json.Unmarshal([]byte(raw), &h) != nil {
		return nil
	}
	return &h
}

// --- consistency across blocks ---

// blocks cuts the out-of-sample dates into n windows.
func blocks(sp *Split, n int) []Window {
	d := sp.OutDates
	if n < 2 || len(d) < n*2 {
		return nil
	}
	var out []Window
	for i := 0; i < n; i++ {
		lo, hi := i*len(d)/n, (i+1)*len(d)/n-1
		out = append(out, Window{Symbols: sp.Symbols, From: d[lo], To: d[hi]})
	}
	return out
}

// consistency replays the candidate and the baseline on each block and
// fails when the candidate trails in more than one.
func (a *Autopilot) consistency(ctx context.Context, s Settings, sp *Split, ev Evaluator, c candidates.Candidate, base map[string]money.Cents) ([]string, error) {
	ws := blocks(sp, s.ConsistencyBlocks)
	if len(ws) == 0 {
		return nil, nil
	}
	behind := 0
	var detail []string
	for _, w := range ws {
		key := w.From + ".." + w.To
		bp, ok := base[key]
		if !ok {
			m, err := a.cfg.Baseline(ctx, w)
			if err != nil {
				return nil, fmt.Errorf("baseline %s: %w", key, err)
			}
			bp = m.NetPnL
			base[key] = bp
		}
		m, err := ev.Evaluate(ctx, c, w)
		if err != nil {
			return nil, err
		}
		if m.NetPnL < bp {
			behind++
			detail = append(detail, fmt.Sprintf("%s: %s vs current %s", key, m.NetPnL, bp))
		}
	}
	if behind > 1 {
		return []string{fmt.Sprintf("inconsistent: trails the current settings in %d of %d out-of-sample blocks (%s)", behind, len(ws), strings.Join(detail, "; "))}, nil
	}
	return nil, nil
}

// --- approval ---

// propose stores a winner as a proposal (nothing changes yet).
func (a *Autopilot) propose(ctx context.Context, run *Run, sc *Scored) (int64, error) {
	now := a.cfg.Now().UTC()
	// A newer proposal replaces older ones.
	if list, err := a.cfg.Store.Changes(ctx, 50); err == nil {
		for _, c := range list {
			if c.Action == ActionPromote && c.Status == StatusProposed {
				c.Status, c.UpdatedAt = StatusSuperseded, now
				c.Reasons = append(c.Reasons, "replaced by a newer proposal")
				_ = a.cfg.Store.UpdateChange(ctx, c)
			}
		}
	}
	ch := Change{CreatedAt: now, UpdatedAt: now, Action: ActionPromote, Status: StatusProposed, RunID: run.ID,
		Source: sc.Candidate.Source, Kind: sc.Candidate.Kind, StrategyID: sc.Candidate.StrategyID, Candidate: sc.Candidate,
		Diff: sc.Diff, Reasons: []string{"passed every guardrail; waiting for approval"},
		Evidence: Evidence{Split: run.Split, Baseline: run.Baseline, Candidate: sc.Result,
			ExpectedPerSession: perSession(sc.Result.OutOfSample), PriorPerSession: perSession(run.Baseline.OutOfSample)}}
	ch.Explanation, ch.ExplanationModel = a.explain(ctx, ch)
	id, err := a.cfg.Store.InsertChange(ctx, ch)
	if err != nil {
		return 0, err
	}
	a.audit(ctx, "proposed", map[string]any{"reason": summaryLine(ch), "change_id": id, "run_id": run.ID, "strategy": ch.StrategyID, "diff": ch.Diff})
	a.notify(ctx, "Autopilot proposes a change to "+ch.StrategyID, summaryLine(ch)+" Approve or dismiss it on the Autopilot page.")
	return id, nil
}

// Approve applies a proposal after re-checking it against the current
// settings. The promotion is then monitored like any other.
func (a *Autopilot) Approve(ctx context.Context, id int64, actor string) (Change, error) {
	ch, err := a.cfg.Store.Change(ctx, id)
	if err != nil {
		return Change{}, err
	}
	if ch.Action != ActionPromote || ch.Status != StatusProposed {
		return Change{}, fmt.Errorf("change #%d is not a proposal waiting for approval", id)
	}
	now := a.cfg.Now().UTC()
	if now.Sub(ch.CreatedAt) > ProposalTTL {
		ch.Status, ch.UpdatedAt = StatusExpired, now
		ch.Reasons = append(ch.Reasons, "expired before approval")
		_ = a.cfg.Store.UpdateChange(ctx, ch)
		return ch, fmt.Errorf("proposal #%d expired; the next run will evaluate again", id)
	}
	s := a.Settings()
	ev := a.evaluator(ch.Candidate)
	if ev == nil {
		return Change{}, fmt.Errorf("no evaluator handles proposal #%d", id)
	}
	if err := ev.Check(ctx, ch.Candidate, s.Step()); err != nil {
		ch.Status, ch.UpdatedAt = StatusSuperseded, now
		ch.Reasons = append(ch.Reasons, "settings changed since the proposal: "+err.Error())
		_ = a.cfg.Store.UpdateChange(ctx, ch)
		return ch, fmt.Errorf("proposal #%d no longer applies: %w", id, err)
	}
	if err := a.checkDrift(ctx, s, ch.Candidate); err != nil {
		return Change{}, err
	}
	if blocked := a.blockedForApproval(ctx, s, id); blocked != "" {
		return Change{}, fmt.Errorf("cannot approve now: %s", blocked)
	}
	a.applyMu.Lock()
	before, after, err := ev.Apply(ctx, ch.Candidate)
	a.applyMu.Unlock()
	if err != nil {
		return Change{}, err
	}
	proposedAt := ch.CreatedAt
	ch.Before, ch.After, ch.Status, ch.CreatedAt, ch.UpdatedAt = before, after, StatusMonitoring, now, now
	ch.Reasons = append(ch.Reasons, fmt.Sprintf("approved by %s (proposed %s)", actor, proposedAt.Format(time.RFC3339)))
	if err := a.cfg.Store.UpdateChange(context.WithoutCancel(ctx), ch); err != nil {
		if rerr := ev.Restore(context.WithoutCancel(ctx), ch.Candidate, before, after); rerr != nil {
			a.cfg.Logger.Error("autopilot: could not undo an unrecorded approval", "err", rerr)
		}
		return Change{}, err
	}
	a.audit(ctx, "promoted", map[string]any{"reason": "approved: " + summaryLine(ch), "change_id": id, "actor": actor,
		"strategy": ch.StrategyID, "diff": ch.Diff, "before": json.RawMessage(before), "after": json.RawMessage(after)})
	a.notify(ctx, "Autopilot change approved", summaryLine(ch))
	return ch, nil
}

// Dismiss declines a proposal.
func (a *Autopilot) Dismiss(ctx context.Context, id int64, actor string) (Change, error) {
	ch, err := a.cfg.Store.Change(ctx, id)
	if err != nil {
		return Change{}, err
	}
	if ch.Action != ActionPromote || ch.Status != StatusProposed {
		return Change{}, fmt.Errorf("change #%d is not a proposal waiting for approval", id)
	}
	ch.Status, ch.UpdatedAt = StatusDismissed, a.cfg.Now().UTC()
	ch.Reasons = append(ch.Reasons, "dismissed by "+actor)
	if err := a.cfg.Store.UpdateChange(ctx, ch); err != nil {
		return Change{}, err
	}
	a.audit(ctx, "dismissed", map[string]any{"reason": "proposal declined", "change_id": id, "actor": actor})
	return ch, nil
}

// blockedForApproval is promotionBlocked without the proposal itself.
func (a *Autopilot) blockedForApproval(ctx context.Context, s Settings, id int64) string {
	if !s.Enabled {
		return "the autopilot is switched off"
	}
	list, err := a.cfg.Store.Changes(ctx, 50)
	if err != nil {
		return "could not read the change history"
	}
	for _, c := range list {
		if c.ID != id && c.Action == ActionPromote && c.Status == StatusMonitoring {
			return fmt.Sprintf("change #%d is still being monitored", c.ID)
		}
	}
	return ""
}

// expireProposals marks old proposals expired.
func (a *Autopilot) expireProposals(ctx context.Context) {
	list, err := a.cfg.Store.Changes(ctx, 50)
	if err != nil {
		return
	}
	now := a.cfg.Now().UTC()
	for _, c := range list {
		if c.Action == ActionPromote && c.Status == StatusProposed && now.Sub(c.CreatedAt) > ProposalTTL {
			c.Status, c.UpdatedAt = StatusExpired, now
			c.Reasons = append(c.Reasons, "expired before approval")
			_ = a.cfg.Store.UpdateChange(ctx, c)
		}
	}
}
