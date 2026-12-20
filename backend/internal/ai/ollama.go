package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ChatRequest is a single-turn structured request.
type ChatRequest struct {
	System      string
	User        string
	Schema      json.RawMessage
	Temperature float64
	Seed        int
	NumCtx      int
}

// ChatResult is the raw model answer and metadata.
type ChatResult struct {
	Model            string
	Content          string
	DoneReason       string
	PromptTokens     int
	CompletionTokens int
	Latency          time.Duration
}

// ModelInfo describes an installed model.
type ModelInfo struct {
	Name          string `json:"name"`
	Digest        string `json:"digest"`
	Size          int64  `json:"size"`
	ParameterSize string `json:"parameter_size,omitempty"`
	Quantization  string `json:"quantization,omitempty"`
	Family        string `json:"family,omitempty"`
}

// Provider is a local model runtime.
type Provider interface {
	Name() string
	Chat(ctx context.Context, model string, req ChatRequest) (ChatResult, error)
	Models(ctx context.Context) ([]ModelInfo, error)
}

// ErrNotLocal is returned when the configured runtime URL is not local.
var ErrNotLocal = errors.New("AI runtime must be local (localhost, a private network address or host.docker.internal); cloud inference is not allowed")

// CheckLocalURL enforces "no cloud AI": the host must be loopback, a private
// or link-local address, localhost, or host.docker.internal.
func CheckLocalURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("invalid AI runtime URL %q", raw)
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" || h == "host.docker.internal" {
		return nil
	}
	if ip := net.ParseIP(h); ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
		return nil
	}
	return fmt.Errorf("%w: %q", ErrNotLocal, raw)
}

// Ollama talks to a local Ollama server.
type Ollama struct {
	base string
	http *http.Client
}

// NewOllama builds a client; baseURL must be local.
func NewOllama(baseURL string, timeout time.Duration) (*Ollama, error) {
	if err := CheckLocalURL(baseURL); err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	return &Ollama{base: strings.TrimRight(baseURL, "/"), http: &http.Client{Timeout: timeout}}, nil
}

func (o *Ollama) Name() string { return "ollama" }

// Chat sends one non-streaming chat request with a JSON-schema format.
func (o *Ollama) Chat(ctx context.Context, model string, req ChatRequest) (ChatResult, error) {
	if model == "" {
		return ChatResult{}, errors.New("no model configured (set OLLAMA_MODEL)")
	}
	body := map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": req.System},
			{"role": "user", "content": req.User},
		},
		"stream":     false,
		"think":      false,
		"keep_alive": "10m",
		"options": map[string]any{
			"temperature": req.Temperature,
			"seed":        req.Seed,
			"num_ctx":     max(req.NumCtx, 2048),
		},
	}
	if len(req.Schema) > 0 {
		body["format"] = req.Schema
	}
	b, _ := json.Marshal(body)
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, o.base+"/api/chat", bytes.NewReader(b))
	if err != nil {
		return ChatResult{}, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	start := time.Now()
	resp, err := o.http.Do(hreq)
	if err != nil {
		return ChatResult{}, fmt.Errorf("ollama unreachable at %s: %w", o.base, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return ChatResult{}, fmt.Errorf("ollama HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	var out struct {
		Model   string `json:"model"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Done            bool   `json:"done"`
		DoneReason      string `json:"done_reason"`
		PromptEvalCount int    `json:"prompt_eval_count"`
		EvalCount       int    `json:"eval_count"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return ChatResult{}, fmt.Errorf("ollama: decode response: %w", err)
	}
	if !out.Done {
		return ChatResult{}, errors.New("ollama: response not complete")
	}
	return ChatResult{
		Model: out.Model, Content: out.Message.Content, DoneReason: out.DoneReason,
		PromptTokens: out.PromptEvalCount, CompletionTokens: out.EvalCount, Latency: time.Since(start),
	}, nil
}

// Models lists installed models (GET /api/tags).
func (o *Ollama) Models(ctx context.Context) ([]ModelInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.base+"/api/tags", nil)
	if err != nil {
		return nil, err
	}
	resp, err := o.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ollama unreachable at %s: %w", o.base, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ollama HTTP %d", resp.StatusCode)
	}
	var tags struct {
		Models []struct {
			Name    string `json:"name"`
			Digest  string `json:"digest"`
			Size    int64  `json:"size"`
			Details struct {
				Family            string `json:"family"`
				ParameterSize     string `json:"parameter_size"`
				QuantizationLevel string `json:"quantization_level"`
			} `json:"details"`
		} `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&tags); err != nil {
		return nil, err
	}
	out := make([]ModelInfo, 0, len(tags.Models))
	for _, m := range tags.Models {
		out = append(out, ModelInfo{Name: m.Name, Digest: m.Digest, Size: m.Size, Family: m.Details.Family,
			ParameterSize: m.Details.ParameterSize, Quantization: m.Details.QuantizationLevel})
	}
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
