// Package heartbeat is the app's dead-man's switch and phone kill switch.
//
// Alerts can only be sent while the app is alive, so a crashed process, a
// sleeping Mac or a lost internet connection would otherwise be silent.
// Pinger reports "I am alive and healthy" to an outside check service
// (healthchecks.io, Uptime Kuma push monitors, Better Stack heartbeats, ...)
// every interval; the service alerts the phone when pings stop. While the
// app is unhealthy it pings the optional failure URL instead, or stays
// silent so the outside service alerts anyway.
//
// RemoteKill listens on a private ntfy topic so the kill switch can be
// engaged from a phone. It can only ever ENGAGE the kill switch (optionally
// flattening positions), never release it, and every command must carry a
// shared secret. Nothing in this package can place an order or turn
// trading on.
package heartbeat

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Health is the app's current health as the heartbeat reports it.
type Health struct {
	OK bool
	// Problems are short, secret-free descriptions (empty when OK).
	Problems []string
}

// Summary is the text sent with a ping: "ok" or the problems.
func (h Health) Summary() string {
	if h.OK {
		return "ok"
	}
	return strings.Join(h.Problems, "; ")
}

// PingerConfig configures the Pinger.
type PingerConfig struct {
	// URL is pinged while healthy (required to run).
	URL string
	// FailURL is pinged while unhealthy. Empty: send nothing while
	// unhealthy, so the outside service raises its "missed ping" alert.
	FailURL  string
	Interval time.Duration
	Logger   *slog.Logger
	Client   *http.Client
}

// Status is the last ping result (for the dashboard).
type Status struct {
	Enabled  bool       `json:"enabled"`
	LastPing *time.Time `json:"last_ping,omitempty"`
	LastOK   bool       `json:"last_ok"`
	Healthy  bool       `json:"healthy"`
	Summary  string     `json:"summary"`
	Error    string     `json:"error,omitempty"`
	Interval int        `json:"interval_seconds"`
	// FailURLSet says whether unhealthy states are reported actively.
	FailURLSet bool `json:"fail_url_set"`
}

// Pinger sends the heartbeat.
type Pinger struct {
	cfg    PingerConfig
	health func(context.Context) Health
	now    func() time.Time

	mu   sync.Mutex
	last Status
}

// NewPinger builds a pinger. health is called before every ping.
func NewPinger(cfg PingerConfig, health func(context.Context) Health) *Pinger {
	if cfg.Interval <= 0 {
		cfg.Interval = time.Minute
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 10 * time.Second}
	}
	p := &Pinger{cfg: cfg, health: health, now: time.Now}
	p.last = Status{Enabled: cfg.URL != "", Interval: int(cfg.Interval / time.Second), FailURLSet: cfg.FailURL != ""}
	return p
}

// Status returns the last ping result.
func (p *Pinger) Status() Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.last
}

// Run pings at once and then every interval until ctx is done. It does
// nothing when no URL is configured.
func (p *Pinger) Run(ctx context.Context) {
	if p.cfg.URL == "" {
		return
	}
	t := time.NewTicker(p.cfg.Interval)
	defer t.Stop()
	for {
		p.Beat(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Beat checks health and sends one ping.
func (p *Pinger) Beat(ctx context.Context) {
	if p.cfg.URL == "" {
		return
	}
	h := p.health(ctx)
	target := p.cfg.URL
	if !h.OK {
		target = p.cfg.FailURL
	}
	now := p.now().UTC()
	st := Status{Enabled: true, Healthy: h.OK, Summary: h.Summary(), Interval: int(p.cfg.Interval / time.Second), FailURLSet: p.cfg.FailURL != ""}
	if target == "" {
		// Unhealthy without a failure URL: stay silent on purpose.
		st.Error = "unhealthy: ping withheld so the outside check alerts"
		p.mu.Lock()
		st.LastPing, st.LastOK = p.last.LastPing, p.last.LastOK
		p.last = st
		p.mu.Unlock()
		return
	}
	err := p.send(ctx, target, st.Summary)
	st.LastPing = &now
	st.LastOK = err == nil
	if err != nil {
		st.Error = err.Error()
		p.cfg.Logger.Warn("heartbeat ping failed", "err", err)
	}
	p.mu.Lock()
	p.last = st
	p.mu.Unlock()
}

func (p *Pinger) send(ctx context.Context, target, body string) error {
	if len(body) > 1000 {
		body = body[:1000]
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * 2 * time.Second):
			}
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		req, err := http.NewRequestWithContext(cctx, http.MethodPost, target, strings.NewReader(body))
		if err != nil {
			cancel()
			return err
		}
		req.Header.Set("Content-Type", "text/plain; charset=utf-8")
		req.Header.Set("User-Agent", "gopher-capital-heartbeat")
		resp, err := p.cfg.Client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if resp.StatusCode < 300 {
				cancel()
				return nil
			}
			err = fmt.Errorf("heartbeat service answered %d", resp.StatusCode)
		}
		cancel()
		lastErr = redact(err)
	}
	return lastErr
}

// redact removes the URL (which is itself the secret of the check) from
// transport errors before they reach logs or the dashboard.
func redact(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("heartbeat request failed: %w", ue.Err)
	}
	return err
}

// KillCommand is a parsed phone command.
type KillCommand struct {
	Flatten bool
}

// ParseCommand reads "kill <secret>" or "flatten <secret>" (case-insensitive
// verb, exact secret). ok is false for anything else.
func ParseCommand(text, secret string) (KillCommand, bool) {
	if secret == "" {
		return KillCommand{}, false
	}
	f := strings.Fields(strings.TrimSpace(text))
	if len(f) != 2 {
		return KillCommand{}, false
	}
	if subtle.ConstantTimeCompare([]byte(f[1]), []byte(secret)) != 1 {
		return KillCommand{}, false
	}
	switch strings.ToLower(f[0]) {
	case "kill", "stop":
		return KillCommand{}, true
	case "flatten":
		return KillCommand{Flatten: true}, true
	}
	return KillCommand{}, false
}

// RemoteKillConfig configures the phone kill switch.
type RemoteKillConfig struct {
	Server string // e.g. https://ntfy.sh
	Topic  string // private, hard-to-guess topic name
	Secret string // must follow the verb in every command
	Logger *slog.Logger
	Client *http.Client // must not have a short overall timeout (streaming)
}

// RemoteKill listens for phone commands.
type RemoteKill struct {
	cfg    RemoteKillConfig
	engage func(ctx context.Context, cmd KillCommand, note string) error
	now    func() time.Time

	mu        sync.Mutex
	connected bool
	lastErr   string
	lastCmd   *time.Time
}

// RemoteKillStatus is shown on the dashboard (never the topic or secret).
type RemoteKillStatus struct {
	Enabled     bool       `json:"enabled"`
	Connected   bool       `json:"connected"`
	Error       string     `json:"error,omitempty"`
	LastCommand *time.Time `json:"last_command,omitempty"`
}

// NewRemoteKill builds the listener. engage is called for every valid
// command (it must only engage the kill switch).
func NewRemoteKill(cfg RemoteKillConfig, engage func(ctx context.Context, cmd KillCommand, note string) error) *RemoteKill {
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{}
	}
	cfg.Server = strings.TrimRight(cfg.Server, "/")
	return &RemoteKill{cfg: cfg, engage: engage, now: time.Now}
}

// Enabled reports whether a topic and secret are configured.
func (r *RemoteKill) Enabled() bool {
	return r.cfg.Topic != "" && r.cfg.Secret != "" && r.cfg.Server != ""
}

// Status returns the listener state.
func (r *RemoteKill) Status() RemoteKillStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return RemoteKillStatus{Enabled: r.Enabled(), Connected: r.connected, Error: r.lastErr, LastCommand: r.lastCmd}
}

// Run listens until ctx is done, reconnecting with backoff. Only messages
// published after the listener started are acted on, so an old command
// can never re-engage the switch after a restart.
func (r *RemoteKill) Run(ctx context.Context) {
	if !r.Enabled() {
		return
	}
	since := r.now().Unix()
	backoff := 2 * time.Second
	for ctx.Err() == nil {
		last, err := r.listen(ctx, since)
		if last > since {
			since = last
		}
		r.mu.Lock()
		r.connected = false
		if err != nil && ctx.Err() == nil {
			r.lastErr = err.Error()
		}
		r.mu.Unlock()
		if err != nil && ctx.Err() == nil {
			r.cfg.Logger.Warn("phone kill switch listener disconnected", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if err != nil {
			backoff = min(backoff*2, 2*time.Minute)
		} else {
			backoff = 2 * time.Second
		}
	}
}

type ntfyEvent struct {
	ID      string `json:"id"`
	Time    int64  `json:"time"`
	Event   string `json:"event"`
	Message string `json:"message"`
}

// listen streams one connection; it returns the newest message time seen.
func (r *RemoteKill) listen(ctx context.Context, since int64) (int64, error) {
	u := r.cfg.Server + "/" + url.PathEscape(r.cfg.Topic) + "/json?since=" + fmt.Sprint(since)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return since, err
	}
	req.Header.Set("User-Agent", "gopher-capital-killswitch")
	resp, err := r.cfg.Client.Do(req)
	if err != nil {
		return since, redact(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return since, fmt.Errorf("ntfy answered %d", resp.StatusCode)
	}
	r.mu.Lock()
	r.connected, r.lastErr = true, ""
	r.mu.Unlock()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 64*1024)
	newest := since
	for sc.Scan() {
		var ev ntfyEvent
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Event != "message" {
			continue
		}
		if ev.Time <= since && ev.Time != 0 {
			continue // published before we started listening
		}
		if ev.Time > newest {
			newest = ev.Time
		}
		cmd, ok := ParseCommand(ev.Message, r.cfg.Secret)
		if !ok {
			r.cfg.Logger.Warn("phone kill switch: ignored a message that is not a valid command")
			continue
		}
		note := "engaged from phone"
		if cmd.Flatten {
			note = "engaged from phone (flatten)"
		}
		now := r.now().UTC()
		r.mu.Lock()
		r.lastCmd = &now
		r.mu.Unlock()
		if err := r.engage(context.WithoutCancel(ctx), cmd, note); err != nil {
			r.cfg.Logger.Error("phone kill switch: engage failed", "err", err)
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return newest, redact(err)
	}
	return newest, nil
}
