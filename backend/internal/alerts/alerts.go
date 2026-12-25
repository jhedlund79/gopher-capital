// Package alerts sends short notifications about important events: macOS
// notifications on the computer running the server and, if configured, a
// push through ntfy. Every alert is also kept in memory for the dashboard
// (which can show browser notifications) and recorded in the audit log.
// Alerts never contain credentials or account identifiers.
package alerts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/settings"
)

// Alert is one notification.
type Alert struct {
	ID       int64     `json:"id"`
	Time     time.Time `json:"time"`
	Kind     string    `json:"kind"`
	Title    string    `json:"title"`
	Body     string    `json:"body"`
	Priority string    `json:"priority"` // default | high
	Channels []string  `json:"channels"` // where it was delivered
	// Failed lists wanted channels that did not accept it.
	Failed []string `json:"failed,omitempty"`
	// Err is why the phone is in Failed.
	Err error `json:"-"`
}

// Recorder persists alerts (audit log). Optional.
type Recorder func(ctx context.Context, a Alert)

// Notifier sends alerts.
type Notifier struct {
	log    *slog.Logger
	client *http.Client
	record Recorder
	now    func() time.Time
	// desktop is replaceable in tests.
	desktop func(ctx context.Context, title, body string) error

	mu     sync.Mutex
	cfg    settings.Alerts
	recent []Alert
	nextID int64
	last   map[string]time.Time // dedupe key → last sent
}

// New builds a Notifier.
func New(cfg settings.Alerts, log *slog.Logger, record Recorder) *Notifier {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Notifier{log: log, client: &http.Client{Timeout: 10 * time.Second}, record: record, now: time.Now,
		desktop: macNotify, cfg: cfg, last: map[string]time.Time{}, nextID: 1}
}

// Configure replaces the configuration.
func (n *Notifier) Configure(cfg settings.Alerts) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.cfg = cfg
}

// HighPriority kinds are sent with high priority.
var highPriority = map[string]bool{"risk_halt": true, "emergency": true, "data_stale": true, "ai_down": true, "health": true}

// dedupeWindow suppresses the same alert repeating.
const dedupeWindow = 10 * time.Minute

// Send delivers an alert (best effort: failures are logged). It returns the
// alert with where it went, or an empty one when it repeats a recent alert.
func (n *Notifier) Send(ctx context.Context, kind, title, body string) Alert {
	return n.SendImage(ctx, kind, title, body, nil)
}

// SendImage is Send with a PNG picture for the phone (nil for none). The
// other channels show the text alone.
func (n *Notifier) SendImage(ctx context.Context, kind, title, body string, png []byte) Alert {
	n.mu.Lock()
	cfg := n.cfg
	now := n.now()
	key := kind + "|" + title + "|" + body
	if t, ok := n.last[key]; ok && now.Sub(t) < dedupeWindow {
		n.mu.Unlock()
		return Alert{}
	}
	n.last[key] = now
	for k, t := range n.last { // bounded memory
		if now.Sub(t) > time.Hour {
			delete(n.last, k)
		}
	}
	a := Alert{ID: n.nextID, Time: now.UTC(), Kind: kind, Title: clip(title, 120), Body: clip(body, 500), Priority: "default", Channels: []string{"dashboard"}}
	n.nextID++
	if highPriority[kind] {
		a.Priority = "high"
	}
	wanted := wants(cfg, kind)
	n.mu.Unlock()

	if wanted && cfg.Desktop && n.desktop != nil {
		if err := n.desktop(ctx, "Gopher Capital: "+a.Title, a.Body); err != nil {
			n.log.Debug("desktop alert failed", "err", err)
		} else {
			a.Channels = append(a.Channels, "desktop")
		}
	}
	if wanted && cfg.NtfyTopic != "" && cfg.NtfyServer != "" {
		if err := n.phone(ctx, cfg, a, png); err != nil {
			n.log.Warn("ntfy alert failed", "err", err)
			a.Failed, a.Err = append(a.Failed, "ntfy"), err
		} else {
			a.Channels = append(a.Channels, "ntfy")
		}
	}
	n.mu.Lock()
	n.recent = append(n.recent, a)
	if len(n.recent) > 200 {
		n.recent = n.recent[len(n.recent)-200:]
	}
	n.mu.Unlock()
	if n.record != nil {
		n.record(context.WithoutCancel(ctx), a)
	}
	n.log.Info("alert", "kind", kind, "title", a.Title, "channels", a.Channels)
	return a
}

// Push sends an alert to the phone alone: a retry for one that Send lists as
// failed, without showing it on this computer again. It returns false without
// an error when phone alerts, or this kind, have been switched off since.
func (n *Notifier) Push(ctx context.Context, kind, title, body string) (bool, error) {
	return n.PushImage(ctx, kind, title, body, nil)
}

// PushImage is Push with a PNG picture (nil for none).
func (n *Notifier) PushImage(ctx context.Context, kind, title, body string, png []byte) (bool, error) {
	n.mu.Lock()
	cfg := n.cfg
	n.mu.Unlock()
	if cfg.NtfyTopic == "" || cfg.NtfyServer == "" || !wants(cfg, kind) {
		return false, nil
	}
	err := n.phone(ctx, cfg, Alert{Kind: kind, Title: clip(title, 120), Body: clip(body, 500), Priority: "default"}, png)
	return err == nil, err
}

// Wants reports whether alerts of this kind are switched on.
func (n *Notifier) Wants(kind string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return wants(n.cfg, kind)
}

func wants(cfg settings.Alerts, kind string) bool {
	return len(cfg.Events) == 0 || slices.Contains(cfg.Events, kind)
}

// Since returns alerts with id > after (oldest first).
func (n *Notifier) Since(after int64) []Alert {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := []Alert{}
	for _, a := range n.recent {
		if a.ID > after {
			out = append(out, a)
		}
	}
	return out
}

// errRefused is an answer from the push service other than success.
var errRefused = errors.New("refused")

// NotDelivered tells whether err means that the message certainly did not
// arrive: the service refused it, or there was no connection to it. After any
// other error it may have arrived with only the answer lost.
func NotDelivered(err error) bool {
	var op *net.OpError
	return errors.Is(err, errRefused) || errors.As(err, &op) && op.Op == "dial"
}

// phone sends a to the phone, with the picture if the server takes it: some
// servers allow no attachments, or have a limit on them. Without an answer it
// sends nothing more, because the picture may have arrived.
func (n *Notifier) phone(ctx context.Context, cfg settings.Alerts, a Alert, png []byte) error {
	if len(png) > 0 {
		err := n.ntfy(ctx, cfg, a, png)
		if !errors.Is(err, errRefused) {
			return err
		}
		n.log.Warn("ntfy did not take the picture, sending the text alone", "err", err)
	}
	return n.ntfy(ctx, cfg, a, nil)
}

func (n *Notifier) ntfy(ctx context.Context, cfg settings.Alerts, a Alert, png []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var body io.Reader = strings.NewReader(a.Body)
	if png != nil {
		body = bytes.NewReader(png)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.NtfyServer+"/"+cfg.NtfyTopic, body)
	if err != nil {
		return err
	}
	if png != nil { // the body is the picture, so the text goes in a header; ntfy turns \n into line breaks
		req.Header.Set("Filename", "summary.png")
		req.Header.Set("Message", mime.BEncoding.Encode("utf-8", strings.ReplaceAll(a.Body, "\n", `\n`)))
	}
	req.Header.Set("Title", headerSafe("Gopher Capital: "+a.Title))
	req.Header.Set("Tags", "chart_with_upwards_trend")
	if a.Priority == "high" {
		req.Header.Set("Priority", "high")
	}
	resp, err := n.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("ntfy: %w: HTTP %d", errRefused, resp.StatusCode)
	}
	return nil
}

// macNotify shows a notification with osascript. Title and body are passed
// as arguments (never interpolated into the script).
func macNotify(ctx context.Context, title, body string) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("desktop notifications need macOS")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "osascript",
		"-e", "on run argv",
		"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
		"-e", "end run", title, body).Run()
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

func headerSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e {
			return ' '
		}
		return r
	}, s)
}
