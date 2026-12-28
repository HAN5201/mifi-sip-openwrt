package yak

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kanoqwq/e5-sip-gateway/internal/config"
	"github.com/kanoqwq/e5-sip-gateway/internal/e5"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSendUsesAnonymousCallDetails(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if r.URL.String() != endpoint || r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Fatal("incorrect relay request")
		}
		if len(body) != 5 || len(body["call_id"]) != 32 || body["token"] != "fixture" ||
			body["type"] != "voip" || body["caller_uri"] != "sip:anonymous@anonymous.invalid" ||
			body["caller_name"] != "Incoming call" {
			t.Fatalf("unexpected relay payload: %v", body)
		}
		return &http.Response{StatusCode: http.StatusAccepted, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	if err := send(context.Background(), client, "fixture"); err != nil {
		t.Fatal(err)
	}
}

func TestWatcherSelectsSlotAndDeduplicatesWakeups(t *testing.T) {
	watcher := NewWatcher()
	type notification struct {
		token string
		ctx   context.Context
	}
	sent := make(chan notification, 4)
	watcher.send = func(ctx context.Context, token string) error {
		sent <- notification{token, ctx}
		<-ctx.Done()
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := config.Config{
		Enabled: true,
		Accounts: []config.Account{
			{Username: "first", Enabled: true, Incoming: true, SIM: 1},
			{Username: "duplicate", Enabled: true, Incoming: true, SIM: 1},
			{Username: "second", Enabled: true, Incoming: true, SIM: 1},
			{Username: "other-slot", Enabled: true, Incoming: true, SIM: 0},
			{Username: "outbound-only", Enabled: true, SIM: 1},
		},
		YakPush: map[string]config.YakPush{
			"first":         {Enabled: true, Token: "one"},
			"duplicate":     {Enabled: true, Token: "one"},
			"second":        {Enabled: true, Token: "two"},
			"other-slot":    {Enabled: true, Token: "other"},
			"outbound-only": {Enabled: true, Token: "outbound"},
		},
	}
	slot := 1
	snapshot := e5.Snapshot{ObserverReady: true, Calls: []e5.Call{
		{ID: "call-id", Direction: "incoming", State: "ringing-in", Card: &slot},
	}}
	watcher.Observe(ctx, snapshot, cfg)
	received := make(map[string]context.Context)
	for range 2 {
		select {
		case event := <-sent:
			received[event.token] = event.ctx
		case <-time.After(time.Second):
			t.Fatal("missing notification")
		}
	}
	if received["one"] == nil || received["two"] == nil {
		t.Fatal("wake-ups did not match distinct incoming accounts on the selected slot")
	}
	watcher.Observe(ctx, snapshot, cfg)
	watcher.Observe(ctx, e5.Snapshot{}, cfg)
	if received["one"].Err() == nil || received["two"].Err() == nil {
		t.Fatal("lost observer did not cancel pending delivery")
	}
	watcher.Observe(ctx, snapshot, cfg)
	if len(watcher.sent) != 2 {
		t.Fatal("repeat or missing observation changed deduplication")
	}
	watcher.Observe(ctx, e5.Snapshot{ObserverReady: true}, cfg)
	if len(watcher.sent) != 0 {
		t.Fatal("finished call remained tracked")
	}
}
