// Package yak sends optional YakPhone call wake-ups from published voice events.
package yak

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/kanoqwq/e5-sip-gateway/internal/config"
	"github.com/kanoqwq/e5-sip-gateway/internal/e5"
)

const endpoint = "https://push.yakteam.com/v1/notify"

var client = &http.Client{
	Timeout: 6 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

var selfHostedClient = func() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	direct := *client
	direct.Transport = transport
	return &direct
}()

// Send requests an anonymous wake-up and returns the provider that accepted it.
func Send(ctx context.Context, push config.YakPush) (string, error) {
	return send(ctx, client, selfHostedClient, push)
}

func send(ctx context.Context, hosted, selfHosted *http.Client, push config.YakPush) (string, error) {
	if !push.Ready() {
		return "", errors.New("yak_push_not_configured")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", errors.New("yak_push_failed")
	}
	body := map[string]string{
		"call_id":    hex.EncodeToString(id[:]),
		"caller_uri": "sip:anonymous@anonymous.invalid", "caller_name": "Incoming call",
	}
	if provider := push.Provider(); provider != config.YakHosted {
		origin, err := config.YakServerOrigin(push.URL)
		if err != nil {
			return "", err
		}
		directCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err = post(directCtx, selfHosted, origin+"/v1/call", push.APIKey, body)
		cancel()
		if err == nil {
			return config.YakSelfHosted, nil
		}
		if provider != config.YakFallback || ctx.Err() != nil {
			return "", err
		}
	}
	body["type"] = "voip"
	body["token"] = push.Token
	if err := post(ctx, hosted, endpoint, "", body); err != nil {
		return "", err
	}
	return config.YakHosted, nil
}

func post(ctx context.Context, transport *http.Client, address, key string, payload map[string]string) error {
	body, _ := json.Marshal(payload)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return errors.New("yak_push_failed")
	}
	request.Header.Set("Content-Type", "application/json")
	if key != "" {
		request.Header.Set("Authorization", "Bearer "+key)
	}
	response, err := transport.Do(request)
	if err != nil {
		return errors.New("yak_push_failed")
	}
	defer response.Body.Close()
	if response.StatusCode >= 400 && response.StatusCode < 500 {
		return errors.New("yak_push_rejected")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return errors.New("yak_push_failed")
	}
	return nil
}

type callKey struct {
	id   string
	slot int
}

type deliveryKey struct {
	call callKey
	push config.YakPush
}

type Watcher struct {
	mu   sync.Mutex
	sent map[deliveryKey]context.CancelFunc
	send func(context.Context, config.YakPush) (string, error)
}

func NewWatcher() *Watcher {
	return &Watcher{sent: make(map[deliveryKey]context.CancelFunc), send: Send}
}

func recipients(cfg config.Config) map[int]map[config.YakPush]bool {
	targets := make(map[int]map[config.YakPush]bool)
	if cfg.Enabled {
		for _, account := range cfg.Accounts {
			push := cfg.YakPush[account.Username]
			if account.Enabled && account.Incoming && push.Enabled && push.Ready() {
				if targets[account.SIM] == nil {
					targets[account.SIM] = make(map[config.YakPush]bool)
				}
				push.Mode = push.Provider()
				if push.Mode == config.YakHosted {
					push.URL, push.APIKey = "", ""
				}
				if push.Mode == config.YakSelfHosted {
					push.Token = ""
				}
				targets[account.SIM][push] = true
			}
		}
	}
	return targets
}

func isRinging(state string) bool {
	return state == "ringing-in" || state == "waiting"
}

// Observe does not block the call owner on an HTTPS request. A missing or
// stopped observation cancels in-flight delivery without resetting deduplication.
func (w *Watcher) Observe(ctx context.Context, snapshot e5.Snapshot, cfg config.Config) {
	targets := recipients(cfg)
	calls := make(map[callKey]string)
	if snapshot.ObserverReady {
		for _, call := range snapshot.Calls {
			if call.Direction == "incoming" && call.Card != nil && call.ID != "" && call.State != "terminated" {
				calls[callKey{call.ID, *call.Card}] = call.State
			}
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for key, cancel := range w.sent {
		state, exists := calls[key.call]
		if !isRinging(state) || !targets[key.call.slot][key.push] {
			cancel()
		}
		if snapshot.ObserverReady && !exists {
			delete(w.sent, key)
		}
	}
	for call, state := range calls {
		if !isRinging(state) {
			continue
		}
		for push := range targets[call.slot] {
			key := deliveryKey{call: call, push: push}
			if _, already := w.sent[key]; already {
				continue
			}
			callCtx, cancel := context.WithCancel(ctx)
			w.sent[key] = cancel
			go func() {
				defer cancel()
				_, _ = w.send(callCtx, push)
			}()
		}
	}
}
