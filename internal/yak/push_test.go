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
	if _, err := send(context.Background(), client, nil, config.YakPush{Token: "fixture"}); err != nil {
		t.Fatal(err)
	}
}

func TestSelfHostedPushAndHostedFallback(t *testing.T) {
	for _, code := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		var directID string
		managedCalls := 0
		direct := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			directID = body["call_id"]
			if r.URL.String() != "http://127.0.0.1:8787/v1/call" || r.Header.Get("Authorization") != "Bearer fixture-key" ||
				r.Method != http.MethodPost || len(body) != 3 || len(directID) != 32 {
				t.Fatal("invalid self-hosted request")
			}
			return &http.Response{StatusCode: code, Body: http.NoBody}, nil
		})}
		managed := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			managedCalls++
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if r.URL.String() != endpoint || r.Header.Get("Authorization") != "" ||
				body["call_id"] != directID || body["token"] != "fixture-token" || body["type"] != "voip" {
				t.Fatal("hosted fallback changed the call ID or used the wrong credentials")
			}
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
		})}
		push := config.YakPush{Mode: config.YakFallback, URL: "http://127.0.0.1:8787/", APIKey: "fixture-key", Token: "fixture-token"}
		provider, err := send(context.Background(), managed, direct, push)
		if err != nil {
			t.Fatal(err)
		}
		if code == http.StatusOK && (provider != config.YakSelfHosted || managedCalls != 0) {
			t.Fatal("accepted direct notification should never be sent to both providers")
		}
		if code != http.StatusOK && (provider != config.YakHosted || managedCalls != 1) {
			t.Fatal("failed direct notification should try the configured fallback once")
		}
		push.Mode = config.YakSelfHosted
		if _, err = send(context.Background(), nil, direct, push); (code == http.StatusOK) != (err == nil) {
			t.Fatalf("self-hosted-only mode returned the wrong result: %v", err)
		}
	}
}

func TestWatcherSelectsSlotAndDeduplicatesWakeups(t *testing.T) {
	watcher := NewWatcher()
	type notification struct {
		token string
		ctx   context.Context
	}
	sent := make(chan notification, 4)
	watcher.send = func(ctx context.Context, push config.YakPush) (string, error) {
		sent <- notification{push.Token, ctx}
		<-ctx.Done()
		return "", nil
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
