// Package alpacapaper is a broker.Broker that routes orders to the Alpaca
// PAPER trading API (virtual money) and books the fills it reports in the
// local SQLite ledger, so the session's accounting, reports and
// reconciliation work exactly as with the simulator (D-018, feature #20).
//
// Safety: a client is bound to exactly one host for its whole life.
// NewClient can only reach https://paper-api.alpaca.markets (virtual
// money); NewLiveClient can only reach https://api.alpaca.markets (real
// money, D-057). Every outgoing request is checked again at the transport
// and redirects are never followed, so a paper client can never reach the
// live host and the reverse. The paper broker is selected only when
// TRADING_MODE=paper and PAPER_BROKER_ENABLED=true; the live client only
// when TRADING_MODE=live and LIVE_TRADING_ENABLED=true, and the app wraps
// it in internal/live's gate (arming, dry run). Every order still passes
// the risk engine and the pre-trade safeguards first.
package alpacapaper

import (
	"bytes"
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

	"golang.org/x/time/rate"

	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// PaperBaseURL is the only trading endpoint a paper client may contact.
const PaperBaseURL = "https://paper-api.alpaca.markets"

// PaperHost is PaperBaseURL's host.
const PaperHost = "paper-api.alpaca.markets"

// LiveBaseURL is Alpaca's real-money trading endpoint, reachable only by a
// client built with NewLiveClient.
const LiveBaseURL = "https://api.alpaca.markets"

// LiveHost is LiveBaseURL's host.
const LiveHost = "api.alpaca.markets"

// Alpaca's trading API allows 200 requests per minute per account.
const defaultRatePerMinute = 150

// ClientConfig configures the HTTP client.
type ClientConfig struct {
	KeyID     string
	SecretKey string
	// BaseURL may be left empty. If set it must be exactly the client's
	// base URL (PaperBaseURL or LiveBaseURL).
	BaseURL string
	// HTTPClient's transport is wrapped by a host check (tests substitute
	// the inner transport to reach a fake server).
	HTTPClient    *http.Client
	RatePerMinute int
	Sleep         func(ctx context.Context, d time.Duration) error
}

// Client talks to one Alpaca trading host (paper or live, fixed at
// construction).
type Client struct {
	key, secret string
	base        string
	hostErr     error
	http        *http.Client
	limiter     *rate.Limiter
	sleep       func(ctx context.Context, d time.Duration) error
}

// Errors.
var (
	ErrNotPaper     = errors.New("alpacapaper: only https://" + PaperHost + " is allowed")
	ErrNotLive      = errors.New("alpacapaper: a live client may only reach https://" + LiveHost)
	ErrUnauthorized = errors.New("alpacapaper: Alpaca rejected the API keys (paper keys for paper, live keys for live)")
	ErrNotFound     = errors.New("alpacapaper: not found")
	// ErrUncertain means the request may or may not have taken effect
	// (network error, timeout, 5xx, 429). Resolve by looking the order up.
	ErrUncertain = errors.New("alpacapaper: outcome uncertain")
)

// RejectedError is a definitive refusal from Alpaca (403/422): the order
// was not accepted.
type RejectedError struct {
	Status  int
	Message string
}

func (e *RejectedError) Error() string {
	return fmt.Sprintf("alpaca refused the order (HTTP %d): %s", e.Status, e.Message)
}

// CheckBaseURL accepts "" or exactly PaperBaseURL (trailing slash allowed).
func CheckBaseURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || u.Scheme != "https" || u.Host != PaperHost || (u.Path != "" && u.Path != "/") || u.User != nil || u.RawQuery != "" {
		return fmt.Errorf("%w (got %q)", ErrNotPaper, raw)
	}
	return nil
}

// CheckLiveBaseURL accepts "" or exactly LiveBaseURL (trailing slash allowed).
func CheckLiveBaseURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || u.Scheme != "https" || u.Host != LiveHost || (u.Path != "" && u.Path != "/") || u.User != nil || u.RawQuery != "" {
		return fmt.Errorf("%w (got %q)", ErrNotLive, raw)
	}
	return nil
}

// hostOnly refuses any request that does not go to its one host over
// https, whatever the caller built.
type hostOnly struct {
	host string
	err  error
	next http.RoundTripper
}

func (p hostOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != p.host {
		return nil, fmt.Errorf("%w: refused request to %s://%s", p.err, r.URL.Scheme, r.URL.Host)
	}
	return p.next.RoundTrip(r)
}

// NewClient builds a paper-only client.
func NewClient(cfg ClientConfig) (*Client, error) {
	if err := CheckBaseURL(cfg.BaseURL); err != nil {
		return nil, err
	}
	return newClient(cfg, PaperBaseURL, PaperHost, ErrNotPaper)
}

// NewLiveClient builds a client that can only reach Alpaca's real-money
// host. Two places in internal/app call it, each behind its own lock that only
// Jason arms, and neither buys anything in dry-run mode: the trading strategy
// (TRADING_MODE=live and LIVE_TRADING_ENABLED=true, wrapped in internal/live's
// gate) and monthly investing (AUTOINVEST_MODE=live, internal/autoinvest).
func NewLiveClient(cfg ClientConfig) (*Client, error) {
	if err := CheckLiveBaseURL(cfg.BaseURL); err != nil {
		return nil, err
	}
	return newClient(cfg, LiveBaseURL, LiveHost, ErrNotLive)
}

func newClient(cfg ClientConfig, base, host string, hostErr error) (*Client, error) {
	if cfg.KeyID == "" || cfg.SecretKey == "" {
		return nil, errors.New("alpacapaper: API key and secret are required")
	}
	inner := http.DefaultTransport
	timeout := 20 * time.Second
	if cfg.HTTPClient != nil {
		if cfg.HTTPClient.Transport != nil {
			inner = cfg.HTTPClient.Transport
		}
		if cfg.HTTPClient.Timeout > 0 {
			timeout = cfg.HTTPClient.Timeout
		}
	}
	hc := &http.Client{Transport: hostOnly{host: host, err: hostErr, next: inner}, Timeout: timeout,
		// Never follow a redirect away from the client's host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	rpm := cfg.RatePerMinute
	if rpm <= 0 {
		rpm = defaultRatePerMinute
	}
	sleep := cfg.Sleep
	if sleep == nil {
		sleep = func(ctx context.Context, d time.Duration) error {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-t.C:
				return nil
			}
		}
	}
	return &Client{key: cfg.KeyID, secret: cfg.SecretKey, base: base, hostErr: hostErr, http: hc,
		limiter: rate.NewLimiter(rate.Every(time.Minute/time.Duration(rpm)), 5), sleep: sleep}, nil
}

// do sends one request. idempotent requests (GET, DELETE) are retried on
// 429/5xx/network errors; POST is never retried here (see Broker).
func (c *Client) do(ctx context.Context, method, path string, q url.Values, body, out any) error {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	attempts := 3
	if method == http.MethodPost {
		attempts = 1
	}
	var last error
	for i := 1; i <= attempts; i++ {
		if err := c.limiter.Wait(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("APCA-API-KEY-ID", c.key)
		req.Header.Set("APCA-API-SECRET-KEY", c.secret)
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := c.http.Do(req)
		if err != nil {
			if errors.Is(err, c.hostErr) {
				return err
			}
			last = fmt.Errorf("%w: %s %s: %v", ErrUncertain, method, path, err)
		} else {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
			resp.Body.Close()
			switch {
			case resp.StatusCode >= 200 && resp.StatusCode < 300:
				if out == nil || len(bytes.TrimSpace(b)) == 0 {
					return nil
				}
				if err := json.Unmarshal(b, out); err != nil {
					return fmt.Errorf("%s %s: decode: %w", method, path, err)
				}
				return nil
			case resp.StatusCode == http.StatusUnauthorized:
				return ErrUnauthorized
			case resp.StatusCode == http.StatusNotFound:
				return fmt.Errorf("%w: %s %s", ErrNotFound, method, path)
			case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnprocessableEntity:
				return &RejectedError{Status: resp.StatusCode, Message: apiMessage(b)}
			case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
				last = fmt.Errorf("%w: %s %s: HTTP %d: %s", ErrUncertain, method, path, resp.StatusCode, apiMessage(b))
			default:
				return fmt.Errorf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, apiMessage(b))
			}
		}
		if i < attempts {
			if err := c.sleep(ctx, time.Duration(i)*500*time.Millisecond); err != nil {
				return err
			}
		}
	}
	return last
}

func apiMessage(b []byte) string {
	var m struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(b, &m) == nil && m.Message != "" {
		return m.Message
	}
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// Account is the subset of GET /v2/account the safeguards read. Optional
// fields are pointers: Alpaca removed the pattern-day-trader fields on
// 2026-07-06 (FINRA Regulatory Notice 26-10 replaced the PDT rule with an
// intraday margin standard), so they are only used when present.
type Account struct {
	ID                       string  `json:"id"`
	Status                   string  `json:"status"`
	Currency                 string  `json:"currency"`
	Cash                     Amount  `json:"cash"`
	BuyingPower              Amount  `json:"buying_power"`
	RegTBuyingPower          Amount  `json:"regt_buying_power"`
	NonMarginableBuyingPower Amount  `json:"non_marginable_buying_power"`
	Equity                   Amount  `json:"equity"`
	LastEquity               Amount  `json:"last_equity"`
	Multiplier               Decimal `json:"multiplier"`
	InitialMargin            Amount  `json:"initial_margin"`
	MaintenanceMargin        Amount  `json:"maintenance_margin"`
	TradingBlocked           bool    `json:"trading_blocked"`
	AccountBlocked           bool    `json:"account_blocked"`
	TradeSuspendedByUser     bool    `json:"trade_suspended_by_user"`
	ShortingEnabled          bool    `json:"shorting_enabled"`
	PatternDayTrader         *bool   `json:"pattern_day_trader,omitempty"`
	DaytradeCount            *int    `json:"daytrade_count,omitempty"`
	DaytradingBuyingPower    *string `json:"daytrading_buying_power,omitempty"`
	CashWithdrawable         *string `json:"cash_withdrawable,omitempty"`
	AccruedFees              Amount  `json:"accrued_fees"`
	PendingTransferIn        Amount  `json:"pending_transfer_in"`
	PendingTransferOut       Amount  `json:"pending_transfer_out"`
	IntradayAdjustments      Amount  `json:"intraday_adjustments"`
}

// Decimal is an Alpaca decimal string ("123.45"); empty or null is 0.
type Decimal float64

// UnmarshalJSON accepts a quoted or bare number, or null.
func (d *Decimal) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*d = 0
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fmt.Errorf("decimal %q: %w", s, err)
	}
	*d = Decimal(f)
	return nil
}

// Amount is an Alpaca dollar amount string parsed exactly to cents
// (sub-cent digits are truncated toward zero, so money is never
// overstated). Empty or null is 0.
type Amount money.Cents

// UnmarshalJSON accepts a quoted or bare decimal, or null.
func (a *Amount) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*a = 0
		return nil
	}
	m, err := parseMicros(s)
	if err != nil {
		return err
	}
	*a = Amount(m / 10_000)
	return nil
}

// Cents returns the amount in cents.
func (a Amount) Cents() money.Cents { return money.Cents(a) }

// parseMicros parses a decimal string to millionths (exact up to 6
// decimals; further digits are truncated).
func parseMicros(s string) (int64, error) {
	s = strings.TrimSpace(s)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" {
		whole = "0"
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("decimal %q: %w", s, err)
	}
	for len(frac) < 6 {
		frac += "0"
	}
	f, err := strconv.ParseInt(frac[:6], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("decimal %q: %w", s, err)
	}
	v := w*1_000_000 + f
	if neg {
		v = -v
	}
	return v, nil
}

// priceCents converts a per-share price string to cents, rounding up for
// buys and down for sells (the conservative side for the book).
func priceCents(s string, up bool) (money.Cents, error) {
	m, err := parseMicros(s)
	if err != nil {
		return 0, err
	}
	c := m / 10_000
	if up && m%10_000 != 0 {
		c++
	}
	return money.Cents(c), nil
}

// PriceMicros parses a price string to millionths of a dollar. Averages can
// have fractions of a cent, which Amount drops.
func PriceMicros(s string) (int64, error) { return parseMicros(s) }

// Shares parses a share quantity string to micro-shares (exact up to 6
// decimals; Alpaca reports up to 9, extra digits are rounded to nearest).
func parseShares(s string) (money.Shares, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	whole, frac, _ := strings.Cut(s, ".")
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("qty %q: %w", s, err)
	}
	for len(frac) < 7 {
		frac += "0"
	}
	f, err := strconv.ParseInt(frac[:6], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("qty %q: %w", s, err)
	}
	if frac[6] >= '5' {
		f++
	}
	q := money.Shares(w)*money.ShareUnit + money.Shares(f)
	if neg {
		q = -q
	}
	return q, nil
}

// formatShares writes micro-shares as a decimal string for Alpaca.
func formatShares(q money.Shares) string { return q.String() }

// Order is the subset of Alpaca's order object the broker uses.
type Order struct {
	ID             string  `json:"id"`
	ClientOrderID  string  `json:"client_order_id"`
	Symbol         string  `json:"symbol"`
	Side           string  `json:"side"`
	Type           string  `json:"type"`
	TimeInForce    string  `json:"time_in_force"`
	Qty            string  `json:"qty"`
	FilledQty      string  `json:"filled_qty"`
	FilledAvgPrice *string `json:"filled_avg_price"`
	LimitPrice     *string `json:"limit_price"`
	StopPrice      *string `json:"stop_price"`
	Status         string  `json:"status"`
	CreatedAt      string  `json:"created_at"`
	UpdatedAt      string  `json:"updated_at"`
	FilledAt       *string `json:"filled_at"`
}

// Position is the subset of Alpaca's position object the broker uses.
type Position struct {
	Symbol        string `json:"symbol"`
	Qty           string `json:"qty"`
	Side          string `json:"side"`
	AvgEntryPrice Amount `json:"avg_entry_price"`
	MarketValue   Amount `json:"market_value"`
	CostBasis     Amount `json:"cost_basis"`
}

// OrderRequest is the body of POST /v2/orders.
type OrderRequest struct {
	Symbol        string `json:"symbol"`
	Qty           string `json:"qty"`
	Side          string `json:"side"`
	Type          string `json:"type"`
	TimeInForce   string `json:"time_in_force"`
	LimitPrice    string `json:"limit_price,omitempty"`
	StopPrice     string `json:"stop_price,omitempty"`
	ClientOrderID string `json:"client_order_id"`
}

// Account reads GET /v2/account.
func (c *Client) Account(ctx context.Context) (Account, error) {
	var a Account
	err := c.do(ctx, http.MethodGet, "/v2/account", nil, nil, &a)
	return a, err
}

// Positions reads GET /v2/positions.
func (c *Client) Positions(ctx context.Context) ([]Position, error) {
	var ps []Position
	err := c.do(ctx, http.MethodGet, "/v2/positions", nil, nil, &ps)
	return ps, err
}

// OpenOrders reads GET /v2/orders?status=open.
func (c *Client) OpenOrders(ctx context.Context) ([]Order, error) {
	var os []Order
	err := c.do(ctx, http.MethodGet, "/v2/orders", url.Values{"status": {"open"}, "limit": {"500"}}, nil, &os)
	return os, err
}

// OrdersSince reads every order (any status) created after t, oldest
// first, following pages up to 5,000 orders.
func (c *Client) OrdersSince(ctx context.Context, after time.Time) ([]Order, error) {
	var all []Order
	cursor := after.UTC()
	for page := 0; page < 10; page++ {
		var os []Order
		q := url.Values{"status": {"all"}, "limit": {"500"}, "direction": {"asc"}, "after": {cursor.Format(time.RFC3339Nano)}}
		if err := c.do(ctx, http.MethodGet, "/v2/orders", q, nil, &os); err != nil {
			return nil, err
		}
		all = append(all, os...)
		if len(os) < 500 {
			return all, nil
		}
		last, err := time.Parse(time.RFC3339Nano, os[len(os)-1].CreatedAt)
		if err != nil || !last.After(cursor) {
			return all, nil
		}
		cursor = last
	}
	return all, nil
}

// OrderByClientID reads GET /v2/orders:by_client_order_id. ErrNotFound
// means Alpaca has no order with that id (it was never accepted).
func (c *Client) OrderByClientID(ctx context.Context, clientID string) (Order, error) {
	var o Order
	err := c.do(ctx, http.MethodGet, "/v2/orders:by_client_order_id", url.Values{"client_order_id": {clientID}}, nil, &o)
	return o, err
}

// PlaceOrder sends POST /v2/orders once (never retried here).
func (c *Client) PlaceOrder(ctx context.Context, r OrderRequest) (Order, error) {
	var o Order
	err := c.do(ctx, http.MethodPost, "/v2/orders", nil, r, &o)
	return o, err
}

// CancelOrder sends DELETE /v2/orders/{id}.
func (c *Client) CancelOrder(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v2/orders/"+url.PathEscape(id), nil, nil, nil)
}

// ParseShares parses an Alpaca quantity string into micro-shares.
func ParseShares(s string) (money.Shares, error) { return parseShares(s) }

// ParsePrice parses an Alpaca price string into cents, rounding up (for
// costs) or down.
func ParsePrice(s string, up bool) (money.Cents, error) { return priceCents(s, up) }
