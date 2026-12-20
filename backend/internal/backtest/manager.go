package backtest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// Store persists completed runs.
type Store interface {
	SaveResult(ctx context.Context, r Result) error
	List(ctx context.Context, limit int) ([]json.RawMessage, error)
	Get(ctx context.Context, id string) (json.RawMessage, error)
}

// ErrBusy is returned when a backtest is already running.
var ErrBusy = errors.New("a backtest is already running")

// ErrNotFound is returned by Store.Get for an unknown run.
var ErrNotFound = errors.New("backtest run not found")

// ErrNotRunning is returned by Cancel when nothing is running.
var ErrNotRunning = errors.New("no backtest is running")

// Job is the state of the current or most recent run.
type Job struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`   // run | compare
	Status     string     `json:"status"` // preparing | running | done | failed | cancelled
	Request    Request    `json:"request"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Done       int        `json:"sessions_done"`
	Total      int        `json:"sessions_total"`
	Error      string     `json:"error,omitempty"`
	Summary    *Summary   `json:"summary,omitempty"`
	// Comparison jobs run several backtests in sequence.
	Compare    *CompareRequest `json:"compare,omitempty"`
	Step       string          `json:"step,omitempty"` // what is replaying now
	StepsDone  int             `json:"steps_done,omitempty"`
	StepsTotal int             `json:"steps_total,omitempty"`
}

func (j *Job) active() bool { return j != nil && (j.Status == "running" || j.Status == "preparing") }

// ManagerConfig wires a Manager.
type ManagerConfig struct {
	Source     Source
	NewScratch func(context.Context) (Scratch, error)
	Store      Store
	// Config returns the run configuration (current strategy params, limits
	// and execution assumptions) at start time.
	Config func() Config
	// Prepare, if set, fetches missing history (calendar and bars) before a
	// run when the request asks for it.
	Prepare func(ctx context.Context, req Request) error
	// Variant, if set, applies a named variant (a risk profile ID) to the
	// base configuration and returns its display label. "" and "current"
	// mean the base configuration. Without it only those two are accepted.
	Variant func(base Config, name string) (Config, string, error)
	// StoredAI, if set, returns stored local-AI verdicts for signals
	// generated between from and to, by signal UID. It must never call a
	// model.
	StoredAI func(ctx context.Context, from, to time.Time) (map[string]AIVerdict, error)
	// Comparisons persists comparison results (required for Compare).
	Comparisons CompareStore
	Logger      *slog.Logger
}

// Manager runs one backtest at a time in the background.
type Manager struct {
	cfg  ManagerConfig
	base context.Context

	mu     sync.Mutex
	job    *Job
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewManager builds a Manager. Runs are cancelled when base is done.
func NewManager(base context.Context, cfg ManagerConfig) *Manager {
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	return &Manager{cfg: cfg, base: base}
}

// Current returns a copy of the current or last job (nil if none).
func (m *Manager) Current() *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job == nil {
		return nil
	}
	j := *m.job
	return &j
}

// resolve returns the configuration for a variant name.
func (m *Manager) resolve(base Config, name string) (Config, string, error) {
	if m.cfg.Variant != nil {
		return m.cfg.Variant(base, name)
	}
	if name == "" || name == VariantCurrent {
		return base, "Current settings", nil
	}
	return Config{}, "", fmt.Errorf("unknown profile %q", name)
}

// Start begins a run in the background. fetch asks Prepare to download
// missing history first.
func (m *Manager) Start(req Request, fetch bool) (Job, error) {
	if err := req.Validate(); err != nil {
		return Job{}, err
	}
	if _, _, err := m.resolve(m.cfg.Config(), req.Profile); err != nil {
		return Job{}, err
	}
	if len(req.Strategies) > 0 && m.cfg.Config != nil {
		if _, err := selectStrategies(m.cfg.Config(), req.Strategies); err != nil {
			return Job{}, err
		}
	}
	job, ctx, err := m.begin("run", req, nil, fetch)
	if err != nil {
		return Job{}, err
	}
	m.wg.Add(1)
	go m.run(ctx, job.ID, req, fetch)
	return job, nil
}

// begin registers a new job unless one is active.
func (m *Manager) begin(kind string, req Request, cmp *CompareRequest, fetch bool) (Job, context.Context, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job.active() {
		return Job{}, nil, ErrBusy
	}
	job := &Job{ID: NewRunID(), Kind: kind, Status: "running", Request: req, Compare: cmp, StartedAt: time.Now().UTC()}
	if kind == "compare" {
		job.ID = "cmp_" + job.ID[3:]
	}
	if fetch && m.cfg.Prepare != nil {
		job.Status = "preparing"
	}
	ctx, cancel := context.WithCancel(m.base)
	m.job, m.cancel = job, cancel
	return *job, ctx, nil
}

// Cancel stops the running job (single run or comparison).
func (m *Manager) Cancel() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.job.active() || m.cancel == nil {
		return ErrNotRunning
	}
	m.cancel()
	return nil
}

// finish records a job's final state.
func (m *Manager) finish(log *slog.Logger, err error) {
	now := time.Now().UTC()
	m.update(func(j *Job) {
		j.FinishedAt = &now
		switch {
		case err == nil:
			j.Status, j.Step = "done", ""
		case errors.Is(err, context.Canceled):
			j.Status, j.Error = "cancelled", "cancelled"
		default:
			j.Status, j.Error = "failed", err.Error()
		}
	})
	if err != nil {
		log.Warn("backtest stopped", "err", err)
	}
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.mu.Unlock()
}

func (m *Manager) update(fn func(j *Job)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fn(m.job)
}

func (m *Manager) run(ctx context.Context, id string, req Request, fetch bool) {
	defer m.wg.Done()
	log := m.cfg.Logger.With("backtest", id)
	if fetch && m.cfg.Prepare != nil {
		if err := m.cfg.Prepare(ctx, req); err != nil {
			m.finish(log, err)
			return
		}
		m.update(func(j *Job) { j.Status = "running" })
	}
	cfg, _, err := m.resolve(m.cfg.Config(), req.Profile)
	if err != nil {
		m.finish(log, err)
		return
	}
	cfg.RunID = id
	cfg.Progress = func(done, total int) { m.update(func(j *Job) { j.Done, j.Total = done, total }) }
	log.Info("backtest started", "from", req.From, "to", req.To, "symbols", req.Symbols, "profile", req.Profile)
	res, err := Run(ctx, m.cfg.Source, m.cfg.NewScratch, cfg, req)
	if err == nil {
		err = m.cfg.Store.SaveResult(ctx, res)
	}
	if err != nil {
		m.finish(log, err)
		return
	}
	sum := res.Summary()
	m.update(func(j *Job) { j.Summary = &sum })
	m.finish(log, nil)
	log.Info("backtest done", "trades", res.Metrics.Trades, "net_pnl_cents", res.Metrics.NetPnL, "ms", res.DurationMs)
}

// Wait blocks until any running backtest has finished (used on shutdown).
func (m *Manager) Wait() { m.wg.Wait() }

// List returns stored run summaries, newest first.
func (m *Manager) List(ctx context.Context, limit int) ([]json.RawMessage, error) {
	return m.cfg.Store.List(ctx, limit)
}

// Get returns a stored run's full result.
func (m *Manager) Get(ctx context.Context, id string) (json.RawMessage, error) {
	return m.cfg.Store.Get(ctx, id)
}
