package alpacapaper

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestStreamURLLockedToPaper(t *testing.T) {
	for _, u := range []string{"wss://api.alpaca.markets/stream", "wss://paper-api.alpaca.markets.evil/stream", "ws://10.0.0.1/stream"} {
		if checkStreamURL(u) == nil {
			t.Errorf("%s accepted", u)
		}
	}
	if checkStreamURL(PaperStreamURL) != nil || checkStreamURL("ws://127.0.0.1:9/stream") != nil {
		t.Fatal("paper or loopback refused")
	}
}

func TestTradeStreamAuthListenAndEvents(t *testing.T) {
	var conns atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		n := conns.Add(1)
		ctx := r.Context()
		_, b, err := c.Read(ctx)
		if err != nil {
			return
		}
		var auth map[string]string
		_ = json.Unmarshal(b, &auth)
		if auth["action"] != "auth" || auth["key"] != "PK" || auth["secret"] != "S" {
			t.Errorf("auth %s", b)
		}
		_ = c.Write(ctx, websocket.MessageBinary, []byte(`{"stream":"authorization","data":{"status":"authorized","action":"authenticate"}}`))
		_, b, _ = c.Read(ctx)
		if !strings.Contains(string(b), `"trade_updates"`) {
			t.Errorf("listen %s", b)
		}
		_ = c.Write(ctx, websocket.MessageBinary, []byte(`{"stream":"listening","data":{"streams":["trade_updates"]}}`))
		_ = c.Write(ctx, websocket.MessageBinary, []byte(`{"stream":"trade_updates","data":{"event":"fill","order":{"id":"o1","client_order_id":"mt-abc","symbol":"AAPL","status":"filled"}}}`))
		if n == 1 {
			return // drop the first connection: the stream must reconnect
		}
		<-ctx.Done()
	}))
	defer srv.Close()
	got := make(chan TradeUpdate, 4)
	s, err := NewTradeStream(StreamConfig{KeyID: "PK", SecretKey: "S", URL: "ws" + strings.TrimPrefix(srv.URL, "http") + "/stream",
		Backoff: 10 * time.Millisecond}, func(u TradeUpdate) { got <- u })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	for i := 0; i < 2; i++ {
		select {
		case u := <-got:
			if u.Event != "fill" || u.Order.ClientOrderID != "mt-abc" {
				t.Fatalf("%+v", u)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no event %d", i)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for !s.Status().Connected && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	st := s.Status()
	if !st.Connected || st.Events < 2 || st.Reconnects < 1 {
		t.Fatalf("status %+v", st)
	}
}
