package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

func TestRunAgainstFakeAlpaca(t *testing.T) {
	now := time.Now().UTC()
	open := now.Truncate(5 * time.Minute).Add(-time.Hour)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/v3/calendar/"):
			fmt.Fprintf(w, `{"market":{"acronym":"NYSE","name":"NYSE","timezone":"America/New_York"},"calendar":[{"date":%q,"core_start":%q,"core_end":%q}]}`,
				market.ExchangeDate(open), open.Format(time.RFC3339), open.Add(6*time.Hour).Format(time.RFC3339))
		case strings.HasPrefix(r.URL.Path, "/v2/assets/"):
			fmt.Fprintf(w, `{"id":"x","exchange":"ARCA","symbol":"SPY","status":"active","tradable":true}`)
		case r.URL.Path == "/v2/stocks/bars":
			var b []string
			for ts := open; ts.Add(5 * time.Minute).Before(now); ts = ts.Add(5 * time.Minute) {
				b = append(b, fmt.Sprintf(`{"t":%q,"o":1,"h":1,"l":1,"c":1,"v":1,"n":1,"vw":1}`, ts.Format(time.RFC3339)))
			}
			fmt.Fprintf(w, `{"bars":{"SPY":[%s]},"next_page_token":null}`, strings.Join(b, ","))
		case r.URL.Path == "/v2/stocks/quotes/latest":
			fmt.Fprintf(w, `{"quotes":{"SPY":{"t":%q,"ap":1.01,"bp":1,"as":1,"bs":1}}}`, now.Format(time.RFC3339))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	env := filepath.Join(dir, ".env")
	os.WriteFile(env, []byte(fmt.Sprintf("ALPACA_API_KEY=k\nALPACA_SECRET_KEY=topsecret\nALPACA_DATA_URL=%s\nALPACA_TRADING_URL=%s\nDATABASE_PATH=%s\n",
		srv.URL, srv.URL, filepath.Join(dir, "x.db"))), 0o600)
	for _, k := range []string{"ALPACA_API_KEY", "ALPACA_SECRET_KEY", "ALPACA_DATA_URL", "ALPACA_TRADING_URL", "DATABASE_PATH"} {
		t.Setenv(k, "") // ensure the test's .env is what gets used
		os.Unsetenv(k)
	}

	var out bytes.Buffer
	if err := run(&out, env, "SPY", true); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	s := out.String()
	if !strings.Contains(s, "All checks passed") || !strings.Contains(s, "stored") || strings.Contains(s, "topsecret") {
		t.Errorf("unexpected output:\n%s", s)
	}
}
