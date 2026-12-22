package alerts

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jhedlund79/microtrader-ai/backend/internal/settings"
)

func TestSendChannelsDedupeAndFilter(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.URL.Path+"|"+r.Header.Get("Title")+"|"+r.Header.Get("Priority")+"|"+string(b))
	}))
	defer srv.Close()
	var desk int
	var recorded int
	n := New(settings.Alerts{Desktop: true, NtfyServer: srv.URL, NtfyTopic: "topic123"}, nil, func(context.Context, Alert) { recorded++ })
	n.desktop = func(context.Context, string, string) error { desk++; return nil }
	ctx := context.Background()
	n.Send(ctx, "risk_halt", "Halted", "daily loss")
	n.Send(ctx, "risk_halt", "Halted", "daily loss") // duplicate suppressed
	if len(got) != 1 || got[0] != "/topic123|Gopher Capital: Halted|high|daily loss" || desk != 1 || recorded != 1 {
		t.Fatalf("got %v desk %d rec %d", got, desk, recorded)
	}
	n.Configure(settings.Alerts{Desktop: true, Events: []string{"trade"}})
	n.Send(ctx, "session", "Started", "x")
	if desk != 1 {
		t.Error("filtered event was delivered to desktop")
	}
	if a := n.Since(0); len(a) != 2 || a[0].Channels[2] != "ntfy" || a[1].Channels[0] != "dashboard" || len(a[1].Channels) != 1 {
		t.Errorf("recent %+v", a)
	}
	if len(n.Since(1)) != 1 {
		t.Error("since")
	}
}
