package app

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
)

func TestOffsiteBackupAndDrill(t *testing.T) {
	off := filepath.Join(t.TempDir(), "icloud")
	a := newTestApp(t, map[string]string{"BACKUP_OFFSITE_DIR": off})
	ctx := context.Background()
	if c := a.backupCheck(ctx, time.Now()); c.OK || !strings.Contains(c.Detail, "no backup yet") {
		t.Fatalf("before: %+v", c)
	}
	if code, _, raw := call(t, a, "POST", "/api/v1/backups/drill", "tok", ""); code != 409 {
		t.Fatalf("drill without backups: %d %s", code, raw)
	}
	if code, _, raw := call(t, a, "POST", "/api/v1/backups", "tok", ""); code != 201 {
		t.Fatalf("backup: %d %s", code, raw)
	}
	if list, _ := storage.ListBackups(off); len(list) != 1 {
		t.Fatalf("offsite copies %v", list)
	}
	r, ok := a.lastDrill(ctx)
	if !ok || !r.OK {
		t.Fatalf("drill after backup %+v", r)
	}
	if c := a.backupCheck(ctx, time.Now()); !c.OK || !strings.Contains(c.Detail, "restore drill ok") {
		t.Fatalf("after: %+v", c)
	}
	code, body, raw := call(t, a, "POST", "/api/v1/backups/drill", "tok", "")
	if code != 200 || body["ok"] != true || body["integrity"] != "ok" {
		t.Fatalf("drill: %d %s", code, raw)
	}
	if code, _, _ := call(t, a, "POST", "/api/v1/backups/drill", "", ""); code != 401 {
		t.Fatalf("drill needs the token, got %d", code)
	}
}

func TestBackupCheckWantsOffsite(t *testing.T) {
	a := newTestApp(t, nil)
	if _, err := a.Backup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c := a.backupCheck(context.Background(), time.Now()); c.OK || !strings.Contains(c.Detail, "BACKUP_OFFSITE_DIR") {
		t.Fatalf("%+v", c)
	}
}

func TestOpsShowsAPIMetricsAndRotates(t *testing.T) {
	logs := t.TempDir()
	a := newTestApp(t, map[string]string{"LOG_ROTATE_DIR": logs, "LOG_MAX_MB": "1", "AI_MODE": "off"})
	for range 25 {
		call(t, a, "GET", "/api/v1/health", "", "")
	}
	_, body, raw := call(t, a, "GET", "/api/v1/ops", "", "")
	m, _ := body["api"].(map[string]any)
	if m == nil || m["requests"].(float64) < 25 {
		t.Fatalf("ops api metrics: %s", raw)
	}
	if c, ok := a.apiCheck(); !ok || !c.OK {
		t.Fatalf("api check %+v %v", c, ok)
	}
	if _, ok := a.ollamaCheck(context.Background()); ok {
		t.Fatal("AI off: no ollama check")
	}
	big := filepath.Join(logs, "server.log")
	if err := os.WriteFile(big, make([]byte, 2<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	a.rotateLogs()
	if st, _ := os.Stat(big); st.Size() != 0 {
		t.Fatal("not rotated")
	}
	if _, err := os.Stat(big + ".1.gz"); err != nil {
		t.Fatal(err)
	}
}

func TestReadAuthEndToEnd(t *testing.T) {
	a := newTestApp(t, map[string]string{"API_READ_AUTH": "true"})
	if code, _, _ := call(t, a, "GET", "/api/v1/simulation", "", ""); code != 401 {
		t.Fatalf("anonymous read: %d", code)
	}
	if code, _, _ := call(t, a, "GET", "/api/v1/health", "", ""); code != 200 {
		t.Fatalf("health must stay open: %d", code)
	}
	if code, _, _ := call(t, a, "GET", "/api/v1/simulation", "tok", ""); code != 200 {
		t.Fatalf("bearer read: %d", code)
	}
	r := httptest.NewRequest("POST", "/api/v1/auth/session", nil)
	r.Header.Set("Authorization", "Bearer tok")
	rr := httptest.NewRecorder()
	a.server.Handler.ServeHTTP(rr, r)
	cs := rr.Result().Cookies()
	if rr.Code != 200 || len(cs) != 1 || !cs[0].HttpOnly || cs[0].Value == "tok" {
		t.Fatalf("session: %d %+v", rr.Code, cs)
	}
	r = httptest.NewRequest("GET", "/api/v1/simulation", nil)
	r.AddCookie(cs[0])
	rr = httptest.NewRecorder()
	a.server.Handler.ServeHTTP(rr, r)
	if rr.Code != 200 {
		t.Fatalf("cookie read: %d", rr.Code)
	}
}
