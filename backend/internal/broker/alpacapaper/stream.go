package alpacapaper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// PaperStreamURL is Alpaca's paper trade_updates stream. No other host
// is accepted (D-053).
const PaperStreamURL = "wss://" + PaperHost + "/stream"

// LiveStreamURL is Alpaca's real-money trade_updates stream, used only
// when StreamConfig.Live is set.
const LiveStreamURL = "wss://" + LiveHost + "/stream"

// TradeUpdate is one event from the trade_updates stream.
type TradeUpdate struct {
	Event string `json:"event"`
	Order struct {
		ID            string `json:"id"`
		ClientOrderID string `json:"client_order_id"`
		Symbol        string `json:"symbol"`
		Status        string `json:"status"`
	} `json:"order"`
	Timestamp string `json:"timestamp"`
}

// StreamConfig configures the trade update stream.
type StreamConfig struct {
	KeyID, SecretKey string
	// URL is only replaceable in tests; production always uses
	// PaperStreamURL, or LiveStreamURL when Live is set.
	URL string
	// Live selects the real-money stream (D-057).
	Live   bool
	Logger *slog.Logger
	// HTTPClient is used for the WebSocket handshake (optional).
	HTTPClient *http.Client
	// Backoff caps the reconnect delay (default 1 minute).
	Backoff time.Duration
}

// StreamStatus is shown on the ops page.
type StreamStatus struct {
	Enabled     bool       `json:"enabled"`
	Connected   bool       `json:"connected"`
	Events      int64      `json:"events"`
	LastEvent   *time.Time `json:"last_event,omitempty"`
	Reconnects  int64      `json:"reconnects"`
	Error       string     `json:"error,omitempty"`
	ConnectedAt *time.Time `json:"connected_at,omitempty"`
}

// TradeStream listens to trade_updates and calls OnUpdate for each event.
// It is a wake-up signal only: the broker still books fills from the REST
// order lookup, so a missed or duplicated event changes nothing.
type TradeStream struct {
	cfg      StreamConfig
	onUpdate func(TradeUpdate)
	mu       sync.Mutex
	st       StreamStatus
}

// NewTradeStream validates the configuration.
func NewTradeStream(cfg StreamConfig, onUpdate func(TradeUpdate)) (*TradeStream, error) {
	if cfg.KeyID == "" || cfg.SecretKey == "" {
		return nil, errors.New("alpacapaper: stream needs keys")
	}
	if cfg.URL == "" {
		cfg.URL = PaperStreamURL
		if cfg.Live {
			cfg.URL = LiveStreamURL
		}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if cfg.Backoff <= 0 {
		cfg.Backoff = time.Minute
	}
	return &TradeStream{cfg: cfg, onUpdate: onUpdate, st: StreamStatus{Enabled: true}}, nil
}

// checkStreamURL accepts only the stream for the configured account (or a
// loopback test server): a paper stream can never be pointed at the live
// host and the reverse.
func checkStreamURL(raw string, live bool) error {
	want := PaperStreamURL
	if live {
		want = LiveStreamURL
	}
	if raw == want {
		return nil
	}
	u, err := url.Parse(raw)
	if err == nil && u.Scheme == "ws" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost") {
		return nil
	}
	return fmt.Errorf("alpacapaper: stream URL must be %s", want)
}

// Status reports the connection state.
func (s *TradeStream) Status() StreamStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st
}

// Run connects and reconnects with backoff until ctx ends.
func (s *TradeStream) Run(ctx context.Context) {
	if err := checkStreamURL(s.cfg.URL, s.cfg.Live); err != nil {
		s.setErr(err)
		return
	}
	delay := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := s.session(ctx)
		s.mu.Lock()
		s.st.Connected = false
		if err != nil && ctx.Err() == nil {
			s.st.Error = err.Error()
			s.st.Reconnects++
		}
		s.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > 2*time.Minute {
			delay = time.Second // it was up for a while: retry quickly
		}
		s.cfg.Logger.Warn("trade stream disconnected", "err", err, "retry_in", delay.String())
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, s.cfg.Backoff)
	}
}

func (s *TradeStream) setErr(err error) {
	s.mu.Lock()
	s.st.Error = err.Error()
	s.mu.Unlock()
}

func (s *TradeStream) session(ctx context.Context) error {
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	conn, _, err := websocket.Dial(dctx, s.cfg.URL, &websocket.DialOptions{HTTPClient: s.cfg.HTTPClient})
	cancel()
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)

	send := func(v any) error {
		b, _ := json.Marshal(v)
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return conn.Write(wctx, websocket.MessageText, b)
	}
	if err := send(map[string]string{"action": "auth", "key": s.cfg.KeyID, "secret": s.cfg.SecretKey}); err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	authed := false
	for {
		rctx := ctx
		var cancel context.CancelFunc = func() {}
		if !authed {
			rctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		}
		_, b, err := conn.Read(rctx)
		cancel()
		if err != nil {
			return fmt.Errorf("read: %w", err)
		}
		var msg struct {
			Stream string          `json:"stream"`
			Data   json.RawMessage `json:"data"`
		}
		if json.Unmarshal(b, &msg) != nil {
			continue
		}
		switch msg.Stream {
		case "authorization":
			var a struct {
				Status string `json:"status"`
			}
			_ = json.Unmarshal(msg.Data, &a)
			if a.Status != "authorized" {
				return errors.New("stream authorization refused")
			}
			authed = true
			if err := send(map[string]any{"action": "listen", "data": map[string]any{"streams": []string{"trade_updates"}}}); err != nil {
				return fmt.Errorf("listen: %w", err)
			}
			now := time.Now().UTC()
			s.mu.Lock()
			s.st.Connected, s.st.Error, s.st.ConnectedAt = true, "", &now
			s.mu.Unlock()
			s.cfg.Logger.Info("trade stream connected")
		case "trade_updates":
			var u TradeUpdate
			if json.Unmarshal(msg.Data, &u) != nil || u.Event == "" {
				continue
			}
			now := time.Now().UTC()
			s.mu.Lock()
			s.st.Events++
			s.st.LastEvent = &now
			s.mu.Unlock()
			if s.onUpdate != nil {
				s.onUpdate(u)
			}
		}
	}
}
