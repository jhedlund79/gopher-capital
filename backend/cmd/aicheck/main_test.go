package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunAgainstFakeOllama(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			w.Write([]byte(`{"models":[{"name":"qwen-test:latest","details":{"parameter_size":"27B"}}]}`))
			return
		}
		b, _ := json.Marshal(map[string]any{"model": "qwen-test", "done": true, "message": map[string]string{
			"content": `{"symbol":"AAPL","action":"BUY","confidence":0.7,"reasoning":"Trend and volume agree.","risk_flags":[],"suggested_holding_period":"intraday"}`}})
		w.Write(b)
	}))
	defer srv.Close()
	env := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(env, []byte(fmt.Sprintf("OLLAMA_BASE_URL=%s\nOLLAMA_MODEL=qwen-test\n", srv.URL)), 0o600)
	for _, k := range []string{"OLLAMA_BASE_URL", "OLLAMA_MODEL", "AI_MODE"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	var out bytes.Buffer
	if err := run(&out, env, 2); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "All runs returned valid structured output") {
		t.Error(out.String())
	}
}
