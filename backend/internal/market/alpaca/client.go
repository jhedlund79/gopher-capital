// Package alpaca is a read-only Alpaca market-data client. It implements
// market.Provider using only GET requests to market-data, asset and calendar
// endpoints. It contains no order code by design.
package alpaca

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // exchange time zone must be available on every platform

	"golang.org/x/time/rate"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

const (
	DefaultDataURL    = "https://data.alpaca.markets"
	DefaultTradingURL = "https://paper-api.alpaca.markets"

	// The free (Basic) plan allows 200 historical calls per minute. Stay
	// under it so a burst never trips the limit.
	defaultRatePerMinute = 180
	maxAttempts          = 4
	pageLimit            = 10000
	calendarMarket       = "XNYS"
)

var newYork = mustLoad("America/New_York")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

// Config configures the client.
type Config struct {
	KeyID      string
	SecretKey  string
	DataURL    string // default DefaultDataURL
	TradingURL string // default DefaultTradingURL (paper); only used for assets and calendar
	HTTPClient *http.Client
	// RatePerMinute caps outgoing requests. 0 means the default (180).
	RatePerMinute int
	// Sleep is used for retry backoff; tests replace it.
	Sleep func(ctx context.Context, d time.Duration) error
}

// Client is a read-only Alpaca client.
type Client struct {
	cfg     Config
	http    *http.Client
	limiter *rate.Limiter
	sleep   func(ctx context.Context, d time.Duration) error
}

var _ market.Provider = (*Client)(nil)

// ErrUnauthorized means the API keys were rejected.
var ErrUnauthorized = errors.New("alpaca rejected the API keys (check ALPACA_API_KEY / ALPACA_SECRET_KEY)")

// ErrForbidden means the subscription does not cover the request (e.g. SIP on the free plan).
var ErrForbidden = fmt.Errorf("alpaca: %w (the free plan has real-time IEX only; SIP history must be older than 15 minutes)", market.ErrNotPermitted)

// ErrNotFound is returned for unknown symbols or endpoints.
var ErrNotFound = errors.New("alpaca: not found")

// New builds a client. KeyID and SecretKey are required.
func New(cfg Config) (*Client, error) {
	if cfg.KeyID == "" || cfg.SecretKey == "" {
		return nil, errors.New("alpaca: API key and secret are required")
	}
	if cfg.DataURL == "" {
		cfg.DataURL = DefaultDataURL
	}
	if cfg.TradingURL == "" {
		cfg.TradingURL = DefaultTradingURL
	}
	cfg.DataURL = strings.TrimRight(cfg.DataURL, "/")
	cfg.TradingURL = strings.TrimRight(cfg.TradingURL, "/")
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	rpm := cfg.RatePerMinute
	if rpm <= 0 {
		rpm = defaultRatePerMinute
	}
	sleep := cfg.Sleep
	if sleep == nil {
		sleep = sleepCtx
	}
	return &Client{
		cfg:     cfg,
		http:    hc,
		limiter: rate.NewLimiter(rate.Every(time.Minute/time.Duration(rpm)), 10),
		sleep:   sleep,
	}, nil
}

// Name implements market.Provider.
func (c *Client) Name() string { return "alpaca" }

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// get performs a rate-limited GET with retries on 429 and 5xx, decoding the
// JSON body into out. It is the only way this client talks to Alpaca.
func (c *Client) get(ctx context.Context, base, path string, q url.Values, out any) error {
	u := base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := c.limiter.Wait(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("APCA-API-KEY-ID", c.cfg.KeyID)
		req.Header.Set("APCA-API-SECRET-KEY", c.cfg.SecretKey)
		req.Header.Set("Accept", "application/json")

		resp, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lastErr = fmt.Errorf("GET %s: %w", path, err)
		} else {
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
			resp.Body.Close()
			switch {
			case resp.StatusCode == http.StatusOK:
				if readErr != nil {
					return fmt.Errorf("GET %s: read body: %w", path, readErr)
				}
				if err := json.Unmarshal(body, out); err != nil {
					return fmt.Errorf("GET %s: decode: %w", path, err)
				}
				return nil
			case resp.StatusCode == http.StatusUnauthorized:
				return ErrUnauthorized
			case resp.StatusCode == http.StatusForbidden:
				return fmt.Errorf("%w: %s", ErrForbidden, apiMessage(body))
			case resp.StatusCode == http.StatusNotFound:
				return fmt.Errorf("%w: GET %s: %s", ErrNotFound, path, apiMessage(body))
			case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
				lastErr = fmt.Errorf("GET %s: HTTP %d: %s", path, resp.StatusCode, apiMessage(body))
				if attempt < maxAttempts {
					if err := c.sleep(ctx, retryDelay(resp, attempt)); err != nil {
						return err
					}
					continue
				}
			default:
				return fmt.Errorf("GET %s: HTTP %d: %s", path, resp.StatusCode, apiMessage(body))
			}
		}
		if attempt < maxAttempts {
			if err := c.sleep(ctx, backoff(attempt)); err != nil {
				return err
			}
		}
	}
	return lastErr
}

func backoff(attempt int) time.Duration { return time.Duration(1<<(attempt-1)) * time.Second }

func retryDelay(resp *http.Response, attempt int) time.Duration {
	if resp.StatusCode == http.StatusTooManyRequests {
		if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			if d := time.Until(time.Unix(reset, 0)); d > 0 && d <= time.Minute {
				return d
			}
		}
	}
	return backoff(attempt)
}

func apiMessage(body []byte) string {
	var m struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &m) == nil && m.Message != "" {
		return m.Message
	}
	s := strings.TrimSpace(string(body))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

type apiBar struct {
	T  time.Time `json:"t"`
	O  float64   `json:"o"`
	H  float64   `json:"h"`
	L  float64   `json:"l"`
	C  float64   `json:"c"`
	V  int64     `json:"v"`
	N  int64     `json:"n"`
	VW float64   `json:"vw"`
}

// Bars implements market.Provider, following next_page_token until done.
func (c *Client) Bars(ctx context.Context, r market.BarsRequest) (map[string][]market.Bar, error) {
	if len(r.Symbols) == 0 {
		return map[string][]market.Bar{}, nil
	}
	if _, err := r.Timeframe.Duration(); err != nil {
		return nil, err
	}
	feed := r.Feed
	if feed == "" {
		feed = market.FeedIEX
	}
	q := url.Values{}
	q.Set("symbols", strings.Join(r.Symbols, ","))
	q.Set("timeframe", string(r.Timeframe))
	q.Set("start", r.Start.UTC().Format(time.RFC3339))
	q.Set("end", r.End.UTC().Format(time.RFC3339))
	q.Set("limit", strconv.Itoa(pageLimit))
	adj := r.Adjustment
	if adj == "" {
		adj = "raw"
	}
	q.Set("adjustment", adj)
	q.Set("feed", string(feed)) // always explicit: the API default is sip, which the free plan rejects
	q.Set("sort", "asc")

	out := make(map[string][]market.Bar, len(r.Symbols))
	for page := 0; ; page++ {
		if page > 1000 {
			return nil, errors.New("alpaca: too many pages of bars; narrow the request")
		}
		var resp struct {
			Bars          map[string][]apiBar `json:"bars"`
			NextPageToken *string             `json:"next_page_token"`
		}
		if err := c.get(ctx, c.cfg.DataURL, "/v2/stocks/bars", q, &resp); err != nil {
			return nil, err
		}
		for sym, bars := range resp.Bars {
			for _, b := range bars {
				out[sym] = append(out[sym], market.Bar{
					Symbol: sym, Timeframe: r.Timeframe, Start: b.T.UTC(),
					Open: b.O, High: b.H, Low: b.L, Close: b.C,
					Volume: b.V, TradeCount: b.N, VWAP: b.VW, Feed: feed,
				})
			}
		}
		if resp.NextPageToken == nil || *resp.NextPageToken == "" {
			return out, nil
		}
		q.Set("page_token", *resp.NextPageToken)
	}
}

type apiQuote struct {
	T  time.Time `json:"t"`
	AX string    `json:"ax"`
	AP float64   `json:"ap"`
	AS int64     `json:"as"`
	BX string    `json:"bx"`
	BP float64   `json:"bp"`
	BS int64     `json:"bs"`
	C  []string  `json:"c"`
	Z  string    `json:"z"`
}

// LatestQuotes implements market.Provider.
func (c *Client) LatestQuotes(ctx context.Context, symbols []string, feed market.Feed) (map[string]market.Quote, error) {
	if len(symbols) == 0 {
		return map[string]market.Quote{}, nil
	}
	if feed == "" {
		feed = market.FeedIEX
	}
	q := url.Values{}
	q.Set("symbols", strings.Join(symbols, ","))
	q.Set("feed", string(feed))
	var resp struct {
		Quotes map[string]apiQuote `json:"quotes"`
	}
	if err := c.get(ctx, c.cfg.DataURL, "/v2/stocks/quotes/latest", q, &resp); err != nil {
		return nil, err
	}
	out := make(map[string]market.Quote, len(resp.Quotes))
	for sym, x := range resp.Quotes {
		out[sym] = market.Quote{
			Symbol: sym, Time: x.T.UTC(),
			BidPrice: x.BP, BidSize: x.BS, BidExchange: x.BX,
			AskPrice: x.AP, AskSize: x.AS, AskExchange: x.AX,
			Conditions: x.C, Tape: x.Z, Feed: feed,
		}
	}
	return out, nil
}

// Asset implements market.Provider.
func (c *Client) Asset(ctx context.Context, symbol string) (market.Asset, error) {
	var a struct {
		ID       string `json:"id"`
		Class    string `json:"class"`
		Exchange string `json:"exchange"`
		Symbol   string `json:"symbol"`
		Name     string `json:"name"`
		Status   string `json:"status"`
		Tradable bool   `json:"tradable"`
		// A pointer: a missing field must not read as "whole shares only".
		Fractionable *bool `json:"fractionable"`
	}
	if err := c.get(ctx, c.cfg.TradingURL, "/v2/assets/"+url.PathEscape(symbol), nil, &a); err != nil {
		return market.Asset{}, err
	}
	return market.Asset{
		Symbol: a.Symbol, Name: a.Name, Exchange: a.Exchange, Class: a.Class,
		Status: a.Status, Tradable: a.Tradable, ProviderID: a.ID,
		NotFractionable: a.Fractionable != nil && !*a.Fractionable,
	}, nil
}

// Calendar implements market.Provider using the v3 market calendar for
// XNYS, falling back to the older v2 calendar if v3 is unavailable.
func (c *Client) Calendar(ctx context.Context, start, end time.Time) ([]market.Session, error) {
	q := url.Values{}
	q.Set("start", start.In(newYork).Format(time.DateOnly))
	q.Set("end", end.In(newYork).Format(time.DateOnly))

	var v3 struct {
		Calendar []struct {
			Date      string    `json:"date"`
			CoreStart time.Time `json:"core_start"`
			CoreEnd   time.Time `json:"core_end"`
		} `json:"calendar"`
	}
	err := c.get(ctx, c.cfg.TradingURL, "/v3/calendar/"+calendarMarket, q, &v3)
	if errors.Is(err, ErrNotFound) {
		return c.calendarV2(ctx, q)
	}
	if err != nil {
		return nil, err
	}
	out := make([]market.Session, 0, len(v3.Calendar))
	for _, d := range v3.Calendar {
		out = append(out, newSession(d.Date, d.CoreStart, d.CoreEnd))
	}
	return out, nil
}

func (c *Client) calendarV2(ctx context.Context, q url.Values) ([]market.Session, error) {
	var days []struct {
		Date  string `json:"date"`
		Open  string `json:"open"`
		Close string `json:"close"`
	}
	if err := c.get(ctx, c.cfg.TradingURL, "/v2/calendar", q, &days); err != nil {
		return nil, err
	}
	out := make([]market.Session, 0, len(days))
	for _, d := range days {
		open, err1 := time.ParseInLocation("2006-01-02 15:04", d.Date+" "+d.Open, newYork)
		cl, err2 := time.ParseInLocation("2006-01-02 15:04", d.Date+" "+d.Close, newYork)
		if err := errors.Join(err1, err2); err != nil {
			return nil, fmt.Errorf("alpaca calendar: bad day %+v: %w", d, err)
		}
		out = append(out, newSession(d.Date, open, cl))
	}
	return out, nil
}

func newSession(date string, open, close time.Time) market.Session {
	local := close.In(newYork)
	early := local.Hour() < 16
	return market.Session{Date: date, Open: open.UTC(), Close: close.UTC(), EarlyClose: early}
}
