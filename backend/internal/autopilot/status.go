package autopilot

import (
	"context"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/tuner"
)

// Status is the dashboard view of the autopilot.
type Status struct {
	Settings    Settings   `json:"settings"`
	Running     *Run       `json:"running,omitempty"`
	Step        string     `json:"step,omitempty"`
	NextRun     *time.Time `json:"next_run,omitempty"`
	NextRunKind string     `json:"next_run_kind,omitempty"`
	LastRun     *Run       `json:"last_run,omitempty"`
	// Monitoring is the promotion currently being watched.
	Monitoring *Change `json:"monitoring,omitempty"`
	// Recent is the newest automatic promotion or rollback within the
	// last 72 hours (for the header hint).
	Recent     *Change                           `json:"recent,omitempty"`
	Sources    []string                          `json:"sources"`
	NeverTuned []string                          `json:"never_tuned"`
	Bounds     map[string]map[string]tuner.Bound `json:"bounds"`
	// Counts of stored decisions by action.
	Counts map[string]int `json:"counts"`
	// Proposed is the winner waiting for approval (approval mode).
	Proposed *Change `json:"proposed,omitempty"`
	// ApprovalRequired is true when promotions wait for a person.
	ApprovalRequired bool `json:"approval_required"`
	// Holdout is the out-of-sample replay budget in use.
	Holdout *HoldoutState `json:"holdout,omitempty"`
	// Anchors are the parameters each strategy may drift from.
	Anchors map[string]map[string]any `json:"anchors"`
}

// Status builds the dashboard view.
func (a *Autopilot) Status(ctx context.Context) (Status, error) {
	st := Status{Settings: a.Settings(), Sources: a.SourceNames(), NeverTuned: NeverTuned, Bounds: tuner.AllBounds(), Counts: map[string]int{}}
	st.ApprovalRequired = a.approvalRequired(st.Settings)
	st.Holdout = a.HoldoutStatus(ctx)
	st.Anchors = a.Anchors(ctx)
	st.Running, st.Step = a.Running()
	st.NextRun, st.NextRunKind = a.NextRun(ctx)
	runs, err := a.cfg.Store.Runs(ctx, 5)
	if err != nil {
		return st, err
	}
	for i := range runs {
		if runs[i].Status != "running" {
			r := runs[i]
			st.LastRun = &r
			break
		}
	}
	list, err := a.cfg.Store.Changes(ctx, 200)
	if err != nil {
		return st, err
	}
	since := a.cfg.Now().Add(-RecentWindow)
	for i := range list {
		c := list[i]
		st.Counts[c.Action]++
		if st.Monitoring == nil && c.Action == ActionPromote && c.Status == StatusMonitoring {
			st.Monitoring = &c
		}
		if st.Proposed == nil && c.Action == ActionPromote && c.Status == StatusProposed && a.cfg.Now().Sub(c.CreatedAt) <= ProposalTTL {
			st.Proposed = &c
		}
		if st.Recent == nil && (c.Action == ActionPromote || c.Action == ActionRollback) && c.CreatedAt.After(since) {
			st.Recent = &c
		}
	}
	return st, nil
}
