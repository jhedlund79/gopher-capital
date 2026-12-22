package app

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/ai"
	"github.com/jhedlund79/gopher-capital/backend/internal/events"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// Shadow model reviews for the AI model leaderboard. They run after the
// decision for a signal has been made, on one background worker fed by a
// bounded queue: Submit never blocks (a full queue drops the job), each
// model call has its own timeout, and verdicts go to a separate store that
// nothing on the decision path reads.
const (
	shadowQueueSize  = 16
	shadowMaxTimeout = 2 * time.Minute
)

type shadowJob struct {
	uid    string
	ev     strategy.Evaluation
	recent []market.Bar
	sess   market.Session
	feed   market.Feed
}

type shadowRunner struct {
	an      *ai.Analyzer // records into the shadow store
	models  func() []string
	log     *slog.Logger
	bus     *events.Bus
	jobs    chan shadowJob
	dropped atomic.Uint64
	done    atomic.Uint64
}

// timeoutProvider gives every Chat call its own deadline so a slow shadow
// model is cut off without cancelling the store write that follows.
type timeoutProvider struct {
	ai.Provider
	timeout time.Duration
}

func (p timeoutProvider) Chat(ctx context.Context, model string, req ai.ChatRequest) (ai.ChatResult, error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	return p.Provider.Chat(ctx, model, req)
}

func newShadowRunner(p ai.Provider, store ai.Store, cfg ai.Config, timeout time.Duration, models func() []string, bus *events.Bus, log *slog.Logger) *shadowRunner {
	if timeout <= 0 || timeout > shadowMaxTimeout {
		timeout = shadowMaxTimeout
	}
	cfg.Mode, cfg.Model, cfg.ShadowModels = ai.ModeAdvisory, "", nil
	cfg.Logger = log
	var prov ai.Provider
	if p != nil {
		prov = timeoutProvider{Provider: p, timeout: timeout}
	}
	return &shadowRunner{an: ai.NewAnalyzer(prov, store, cfg), models: models, log: log, bus: bus, jobs: make(chan shadowJob, shadowQueueSize)}
}

// Submit queues shadow reviews of an entry signal. It never blocks.
func (r *shadowRunner) Submit(j shadowJob) bool {
	if r == nil || len(r.models()) == 0 {
		return false
	}
	select {
	case r.jobs <- j:
		return true
	default:
		if n := r.dropped.Add(1); n == 1 || n%50 == 0 {
			r.log.Warn("shadow review queue full: skipped (decisions are not affected)", "signal", j.uid, "dropped_total", n)
		}
		return false
	}
}

// Run processes jobs one at a time until ctx ends.
func (r *shadowRunner) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-r.jobs:
			r.process(ctx, j)
		}
	}
}

func (r *shadowRunner) process(ctx context.Context, j shadowJob) {
	for _, m := range r.models() {
		if ctx.Err() != nil {
			return
		}
		an, err := r.an.AnalyzeWith(ctx, m, j.uid, j.ev, j.recent, j.sess, j.feed)
		if err != nil {
			r.log.Error("store shadow verdict", "model", m, "signal", j.uid, "err", err)
			continue
		}
		r.done.Add(1)
		action := ""
		if an.Recommendation != nil {
			action = an.Recommendation.Action
		}
		r.bus.Publish(events.AIShadow, map[string]any{"model": an.Model, "symbol": an.Symbol, "signal_uid": j.uid,
			"valid": an.Valid, "action": action, "latency_ms": an.LatencyMs})
	}
}
