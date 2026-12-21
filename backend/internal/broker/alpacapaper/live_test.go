package alpacapaper_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/alpacapaper"
)

func TestLiveConstructorRefusesOtherHosts(t *testing.T) {
	for _, u := range []string{"https://paper-api.alpaca.markets", "http://api.alpaca.markets", "https://api.alpaca.markets.evil.com",
		"https://api.alpaca.markets/v2", "http://127.0.0.1:9999", "https://user@api.alpaca.markets"} {
		if _, err := alpacapaper.NewLiveClient(alpacapaper.ClientConfig{KeyID: "k", SecretKey: "s", BaseURL: u}); !errors.Is(err, alpacapaper.ErrNotLive) {
			t.Errorf("%s: want ErrNotLive, got %v", u, err)
		}
	}
	for _, u := range []string{"", "https://api.alpaca.markets", "https://api.alpaca.markets/"} {
		if _, err := alpacapaper.NewLiveClient(alpacapaper.ClientConfig{KeyID: "k", SecretKey: "s", BaseURL: u}); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	if _, err := alpacapaper.NewLiveClient(alpacapaper.ClientConfig{}); err == nil {
		t.Error("missing keys accepted")
	}
	// The paper constructor still refuses the live host.
	if _, err := alpacapaper.NewClient(alpacapaper.ClientConfig{KeyID: "k", SecretKey: "s", BaseURL: alpacapaper.LiveBaseURL}); !errors.Is(err, alpacapaper.ErrNotPaper) {
		t.Errorf("paper client accepted the live host: %v", err)
	}
}

func TestLiveRequestsOnlyGoToLiveHost(t *testing.T) {
	fake := newFake()
	srv := httptest.NewServer(fake)
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	c, err := alpacapaper.NewLiveClient(alpacapaper.ClientConfig{KeyID: "PKTEST", SecretKey: "secret", HTTPClient: &http.Client{Transport: redirect{to: u}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Account(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fake.hosts) == 0 {
		t.Fatal("no request")
	}
	for _, h := range fake.hosts {
		if h != alpacapaper.LiveHost {
			t.Fatalf("request host %q", h)
		}
	}
}

