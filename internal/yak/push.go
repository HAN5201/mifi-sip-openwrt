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

// Send requests a wake-up. The relay gets no telephone number, slot, SIP
// username, or local call ID. A successful request only confirms acceptance.
func Send(ctx context.Context, token string) error {
	return send(ctx, client, token)
}

func send(ctx context.Context, transport *http.Client, token string) error {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return errors.New("yak_push_failed")
	}
	body, _ := json.Marshal(map[string]string{
		"token": token, "type": "voip", "call_id": hex.EncodeToString(id[:]),
		"caller_uri": "sip:anonymous@anonymous.invalid", "caller_name": "Incoming call",
	})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("yak_push_failed")
	}
	request.Header.Set("Content-Type", "application/json")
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
	call  callKey
	token string
}

type Watcher struct {
	mu   sync.Mutex
	sent map[deliveryKey]context.CancelFunc
	send func(context.Context, string) error
}

func NewWatcher() *Watcher {
	return &Watcher{sent: make(map[deliveryKey]context.CancelFunc), send: Send}
}

func recipients(cfg config.Config) map[int]map[string]bool {
	tokens := make(map[int]map[string]bool)
	if cfg.Enabled {
		for _, account := range cfg.Accounts {
			push := cfg.YakPush[account.Username]
			if account.Enabled && account.Incoming && push.Enabled && push.Token != "" {
				if tokens[account.SIM] == nil {
					tokens[account.SIM] = make(map[string]bool)
				}
				tokens[account.SIM][push.Token] = true
			}
		}
	}
	return tokens
}

func isRinging(state string) bool {
	return state == "ringing-in" || state == "waiting"
}

// Observe does not block the call owner on an HTTPS request. A missing or
// stopped observation cancels in-flight delivery without resetting deduplication.
func (w *Watcher) Observe(ctx context.Context, snapshot e5.Snapshot, cfg config.Config) {
	tokens := recipients(cfg)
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
		if !isRinging(state) || !tokens[key.call.slot][key.token] {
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
		for token := range tokens[call.slot] {
			key := deliveryKey{call: call, token: token}
			if _, already := w.sent[key]; already {
				continue
			}
			callCtx, cancel := context.WithCancel(ctx)
			w.sent[key] = cancel
			go func() {
				defer cancel()
				_ = w.send(callCtx, token)
			}()
		}
	}
}
