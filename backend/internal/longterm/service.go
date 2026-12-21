package longterm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/news"
)

// Data downloads adjusted daily bars (market.Service).
type Data interface {
	AdjustedDaily(ctx context.Context, symbols []string, from, to time.Time) (map[string][]market.Bar, market.Feed, string, error)
}

// NewsSource is the read-only headline feed.
type NewsSource interface {
	News(ctx context.Context, symbols []string, since time.Time, limit int) ([]market.NewsArticle, error)
}

// Store keeps the config and the latest results across restarts.
type Store interface {
	LoadLongterm(ctx context.Context, key string) ([]byte, bool, error)
	SaveLongterm(ctx context.Context, key string, body []byte, now time.Time) error
}

// Disclaimer is shown with every result.
const Disclaimer = "Research only, not financial advice. The ranking is a mechanical score from past prices and recent headlines; it does not know your taxes, goals or the rest of your portfolio, and it never places orders."

// Holding is how a stock you own ranks this month.
type Holding struct {
	Candidate
	InTop    bool   `json:"in_top"`
	OutOf    int    `json:"out_of"`   // eligible stocks ranked
	Standing string `json:"standing"` // plain description of where it stands
}

// Ranking is one refresh of the list.
type Ranking struct {
	AsOf        string      `json:"as_of"` // last complete trading day used
	GeneratedAt time.Time   `json:"generated_at"`
	Feed        market.Feed `json:"feed"`
	Note        string      `json:"note,omitempty"`
	Config      Config      `json:"config"`
	Top         []Candidate `json:"top"`
	Holdings    []Holding   `json:"holdings"`
	All         []Candidate `json:"all"`
	Eligible    int         `json:"eligible"`
	NewsUsed    bool        `json:"news_used"`
	NewsChecked int         `json:"news_checked"`
	NewsErrors  int         `json:"news_errors"`
	// Benchmark trailing-year return for context.
	BenchmarkReturn1Y float64 `json:"benchmark_return_1y"`
	Disclaimer        string  `json:"disclaimer"`
}

// Status describes the job runner.
type Status struct {
	Running   bool       `json:"running"`
	Kind      string     `json:"kind,omitempty"`
	Step      string     `json:"step,omitempty"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	LastError string     `json:"last_error,omitempty"`
}

// View is GET /api/v1/longterm.
type View struct {
	Available bool            `json:"available"`
	AIReady   bool            `json:"ai_ready"`
	Config    Config          `json:"config"`
	Status    Status          `json:"status"`
	Ranking   *Ranking        `json:"ranking"`
	Backtest  *BacktestResult `json:"backtest"`
	Portfolio *Portfolio      `json:"portfolio"`
}

// Errors returned by Start*.
var (
	ErrBusy        = errors.New("a long-term ranking or backtest is already running")
	ErrUnavailable = errors.New("Alpaca market data is not configured")
)

// Service runs rankings and backtests in the background, one at a time.
type Service struct {
	base   context.Context
	data   Data
	news   NewsSource
	scorer NewsScorer
	store  Store
	now    func() time.Time
	log    *slog.Logger

	calendar func(ctx context.Context) (*market.Calendar, error)

	mu       sync.Mutex
	cfg      Config
	status   Status
	ranking  *Ranking
	backtest *BacktestResult
	// portfolio is replaced, never changed in place, so View can share it.
	portfolio *Portfolio
	checked   string // New York date of the last successful portfolio update
}

// Options builds a Service. news and scorer may be nil.
type Options struct {
	Base   context.Context
	Data   Data
	News   NewsSource
	Scorer NewsScorer
	Store  Store
	Now    func() time.Time
	Logger *slog.Logger
	// Calendar tells the paper portfolio which days traded (optional).
	Calendar func(ctx context.Context) (*market.Calendar, error)
}

const (
	keyConfig    = "config"
	keyRanking   = "ranking"
	keyBacktest  = "backtest"
	keyPortfolio = "portfolio"
)

// New builds a Service and loads saved state.
func New(ctx context.Context, o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	if o.Base == nil {
		o.Base = context.Background()
	}
	s := &Service{base: o.Base, data: o.Data, news: o.News, scorer: o.Scorer, store: o.Store, now: o.Now, log: o.Logger, calendar: o.Calendar, cfg: Defaults()}
	if s.store != nil {
		load := func(key string, v any) {
			b, ok, err := s.store.LoadLongterm(ctx, key)
			if err != nil {
				s.log.Warn("load long-term state", "key", key, "err", err)
				return
			}
			if ok {
				if err := json.Unmarshal(b, v); err != nil {
					s.log.Warn("decode long-term state", "key", key, "err", err)
				}
			}
		}
		var c Config
		load(keyConfig, &c)
		if c.Validate() == nil {
			s.cfg = c
		}
		var r Ranking
		load(keyRanking, &r)
		if r.AsOf != "" {
			s.ranking = &r
		}
		var b BacktestResult
		load(keyBacktest, &b)
		if b.From != "" {
			s.backtest = &b
		}
		var p Portfolio
		load(keyPortfolio, &p)
		if p.Capital > 0 {
			s.portfolio = &p
		}
	}
	return s
}

// View returns the current state.
func (s *Service) View() View {
	s.mu.Lock()
	defer s.mu.Unlock()
	return View{Available: s.data != nil, AIReady: s.scorer != nil, Config: s.cfg, Status: s.status, Ranking: s.ranking, Backtest: s.backtest, Portfolio: s.portfolio}
}

// SetConfig validates and saves the configuration.
func (s *Service) SetConfig(ctx context.Context, c Config) error {
	for i := range c.Universe {
		c.Universe[i] = strings.ToUpper(strings.TrimSpace(c.Universe[i]))
	}
	for i := range c.Holdings {
		c.Holdings[i] = strings.ToUpper(strings.TrimSpace(c.Holdings[i]))
	}
	c.Benchmark = strings.ToUpper(strings.TrimSpace(c.Benchmark))
	if err := c.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	s.cfg = c
	s.mu.Unlock()
	return s.save(ctx, keyConfig, c)
}

func (s *Service) save(ctx context.Context, key string, v any) error {
	if s.store == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.store.SaveLongterm(ctx, key, b, s.now())
}

func (s *Service) start(kind string, run func(ctx context.Context, cfg Config) error) error {
	if s.data == nil {
		return ErrUnavailable
	}
	s.mu.Lock()
	if s.status.Running {
		s.mu.Unlock()
		return ErrBusy
	}
	now := s.now()
	s.status = Status{Running: true, Kind: kind, StartedAt: &now, Step: "starting"}
	cfg := s.cfg
	cfg.Universe, cfg.Holdings = slices.Clone(cfg.Universe), slices.Clone(cfg.Holdings)
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(s.base, 45*time.Minute)
		defer cancel()
		err := run(ctx, cfg)
		s.mu.Lock()
		s.status.Running, s.status.Step = false, ""
		if err != nil {
			s.status.LastError = err.Error()
			s.log.Warn("long-term job failed", "kind", kind, "err", err)
		} else {
			s.status.LastError = ""
		}
		s.mu.Unlock()
	}()
	return nil
}

func (s *Service) step(msg string) {
	s.mu.Lock()
	s.status.Step = msg
	s.mu.Unlock()
}

// StartRanking refreshes the top list in the background.
func (s *Service) StartRanking() error {
	return s.start("ranking", func(ctx context.Context, cfg Config) error {
		r, err := s.rank(ctx, cfg)
		if err != nil {
			return err
		}
		s.mu.Lock()
		s.ranking = r
		s.mu.Unlock()
		return s.save(ctx, keyRanking, r)
	})
}

// StartBacktest runs a backtest over the last years in the background.
func (s *Service) StartBacktest(years int) error {
	if years < 2 || years > 10 {
		return errors.New("years must be 2-10")
	}
	return s.start("backtest", func(ctx context.Context, cfg Config) error {
		to := s.now()
		from := to.AddDate(-years, 0, 0)
		s.step(fmt.Sprintf("downloading %d years of daily prices", years+2))
		bars, _, _, err := s.data.AdjustedDaily(ctx, append(cfg.Symbols(), cfg.Benchmark), from.AddDate(-1, -2, 0), to)
		if err != nil {
			return err
		}
		p, err := BuildPanel(bars, cfg.Benchmark)
		if err != nil {
			return err
		}
		s.step("replaying month by month")
		cfg.Holdings = nil // the backtest ranks the universe only
		res, err := Backtest(p, cfg, from, to)
		if err != nil {
			return err
		}
		s.mu.Lock()
		s.backtest = &res
		s.mu.Unlock()
		return s.save(ctx, keyBacktest, res)
	})
}

func (s *Service) rank(ctx context.Context, cfg Config) (*Ranking, error) {
	now := s.now()
	s.step("downloading daily prices")
	bars, feed, note, err := s.data.AdjustedDaily(ctx, append(cfg.Symbols(), cfg.Benchmark), now.AddDate(-1, -3, 0), now)
	if err != nil {
		return nil, err
	}
	p, err := BuildPanel(bars, cfg.Benchmark)
	if err != nil {
		return nil, err
	}
	i := len(p.Dates) - 1
	if err := latestDayComplete(p, cfg.Symbols(), i); err != nil {
		return nil, err
	}
	r := &Ranking{AsOf: market.ExchangeDate(p.Dates[i]), Feed: feed, Note: note, Config: cfg, Disclaimer: Disclaimer}
	if b := p.Closes[cfg.Benchmark]; i >= daysYear && !math.IsNaN(b[i-daysYear]) {
		r.BenchmarkReturn1Y = b[i]/b[i-daysYear] - 1
	}
	cands := Rank(p, i, cfg, nil)

	scores := map[string]NewsScore{}
	if cfg.NewsWeight > 0 && s.news != nil && s.scorer != nil {
		r.NewsUsed = true
		var check []string
		for _, c := range cands {
			if c.Eligible && len(check) < cfg.NewsCandidates {
				check = append(check, c.Symbol)
			}
		}
		for _, h := range cfg.Holdings {
			if !slices.Contains(check, h) {
				check = append(check, h)
			}
		}
		since := now.AddDate(0, 0, -cfg.NewsDays)
		for k, sym := range check {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			s.step(fmt.Sprintf("reading news with the local AI (%d of %d: %s)", k+1, len(check), sym))
			ns := s.scoreOne(ctx, sym, since)
			if ns.Error != "" {
				r.NewsErrors++
			}
			r.NewsChecked++
			scores[sym] = ns
		}
		cands = Rank(p, i, cfg, scores)
	}
	r.Top = Top(cands, cfg.TopN)
	r.All = cands
	for _, c := range cands {
		if c.Eligible {
			r.Eligible++
		}
	}
	for _, h := range cfg.Holdings {
		for _, c := range cands {
			if c.Symbol == h {
				r.Holdings = append(r.Holdings, holding(c, r.Eligible, cfg.TopN))
			}
		}
	}
	r.GeneratedAt = s.now()
	return r, nil
}

// latestDayComplete refuses to rank when several stocks that traded this week
// have no close for the newest day yet: they would count as not eligible, and
// the paper portfolio would sell them for a month.
func latestDayComplete(p *Panel, symbols []string, i int) error {
	trading, missing := 0, 0
	for _, s := range symbols {
		if math.IsNaN(lastClose(p.Closes[s], i, staleDays)) {
			continue // delisted or unknown
		}
		trading++
		if math.IsNaN(lastClose(p.Closes[s], i, 1)) {
			missing++
		}
	}
	if missing == trading && missing > 0 || missing > 1 && missing*10 > trading {
		return fmt.Errorf("closing prices for %s are not complete yet (%d of %d stocks missing); trying again later",
			market.ExchangeDate(p.Dates[i]), missing, trading)
	}
	return nil
}

func (s *Service) scoreOne(ctx context.Context, sym string, since time.Time) NewsScore {
	arts, err := s.news.News(ctx, []string{sym}, since, 50)
	if err != nil {
		return NewsScore{Error: "news fetch failed: " + err.Error()}
	}
	var hs []string
	for _, a := range arts {
		if !slices.Contains(a.Symbols, sym) {
			continue
		}
		if h := news.Sanitize(a.Headline); h != "" && !slices.Contains(hs, h) {
			hs = append(hs, h)
		}
		if len(hs) == 15 {
			break
		}
	}
	return s.scorer.ScoreNews(ctx, sym, hs)
}

func holding(c Candidate, eligible, topN int) Holding {
	h := Holding{Candidate: c, OutOf: eligible}
	switch {
	case !c.Eligible:
		h.Standing = "Left out of this month's ranking: " + c.Excluded + "."
	case c.Rank <= topN:
		h.InTop = true
		h.Standing = fmt.Sprintf("Ranks #%d of %d, inside the top %d.", c.Rank, eligible, topN)
	case c.Rank <= (eligible+1)/2:
		h.Standing = fmt.Sprintf("Ranks #%d of %d: upper half of the list, but outside the top %d.", c.Rank, eligible, topN)
	default:
		h.Standing = fmt.Sprintf("Ranks #%d of %d: lower half of the list.", c.Rank, eligible)
	}
	return h
}
