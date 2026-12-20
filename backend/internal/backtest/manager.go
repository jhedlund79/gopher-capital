package backtest

import (
	"context"
	"encoding/json"
	"errors"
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

// Job is the state of the current or most recent run.
type Job struct {
	ID         string     `json:"id"`
	Status     string     `json:"status"` // preparing | running | done | failed
	Request    Request    `json:"request"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Done       int        `json:"sessions_done"`
	Total      int        `json:"sessions_total"`
	Error      string     `json:"error,omitempty"`
	Summary    *Summary   `json:"summary,omitempty"`
}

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
	Logger  *slog.Logger
}

// Manager runs one backtest at a time in the background.
type Manager struct {
	cfg  ManagerConfig
	base context.Context

	mu  sync.Mutex
	job *Job
	wg  sync.WaitGroup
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

// Start begins a run in the background. fetch asks Prepare to download
// missing history first.
func (m *Manager) Start(req Request, fetch bool) (Job, error) {
	if err := req.Validate(); err != nil {
		return Job{}, err
	}
	if len(req.Strategies) > 0 && m.cfg.Config != nil {
		if _, err := selectStrategies(m.cfg.Config(), req.Strategies); err != nil {
			return Job{}, err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job != nil && (m.job.Status == "running" || m.job.Status == "preparing") {
		return Job{}, ErrBusy
	}
	job := &Job{ID: NewRunID(), Status: "running", Request: req, StartedAt: time.Now().UTC()}
	if fetch && m.cfg.Prepare != nil {
		job.Status = "preparing"
	}
	m.job = job
	m.wg.Add(1)
	go m.run(job.ID, req, fetch)
	return *job, nil
}

func (m *Manager) update(fn func(j *Job)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fn(m.job)
}

func (m *Manager) run(id string, req Request, fetch bool) {
	defer m.wg.Done()
	ctx := m.base
	log := m.cfg.Logger.With("backtest", id)
	fail := func(err error) {
		log.Warn("backtest failed", "err", err)
		now := time.Now().UTC()
		m.update(func(j *Job) { j.Status, j.Error, j.FinishedAt = "failed", err.Error(), &now })
	}
	if fetch && m.cfg.Prepare != nil {
		if err := m.cfg.Prepare(ctx, req); err != nil {
			fail(err)
			return
		}
		m.update(func(j *Job) { j.Status = "running" })
	}
	cfg := m.cfg.Config()
	cfg.RunID = id
	cfg.Progress = func(done, total int) { m.update(func(j *Job) { j.Done, j.Total = done, total }) }
	log.Info("backtest started", "from", req.From, "to", req.To, "symbols", req.Symbols)
	res, err := Run(ctx, m.cfg.Source, m.cfg.NewScratch, cfg, req)
	if err != nil {
		fail(err)
		return
	}
	if err := m.cfg.Store.SaveResult(ctx, res); err != nil {
		fail(err)
		return
	}
	sum := res.Summary()
	now := time.Now().UTC()
	m.update(func(j *Job) { j.Status, j.Summary, j.FinishedAt = "done", &sum, &now })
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
