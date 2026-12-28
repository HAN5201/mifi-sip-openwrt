package yak

import (
	"encoding/base64"
	"encoding/json"
	"image/png"
	"strings"
	"testing"

	"github.com/kanoqwq/e5-sip-gateway/internal/config"
)

func TestNativeBindingPayloadUsesGatewayEndpoint(t *testing.T) {
	cfg := config.Default()
	cfg.Enabled = true
	cfg.Listen = "192.168.7.1:5077"
	cfg.AdvertiseIP = "192.168.7.2"
	const password = `fixture:password"with?escapes`
	cfg.Accounts = []config.Account{{Username: "test.phone", Password: password, Enabled: true}}

	body, err := bindingPayload(cfg, "test.phone", password, "TCP")
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Type    string
		Version int
		Account struct {
			Server                string
			Port                  int
			Username              string
			Password              string
			Transport             string
			IsEnabled             bool
			RandomContactUsername bool
			DisableVideo          bool
			Expires               int
			EnabledAudioCodecs    []string
		}
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	a := decoded.Account
	if decoded.Type != "yakphone.sip-account" || decoded.Version != 1 ||
		a.Server != "192.168.7.2" || a.Port != 5077 || a.Username != "test.phone" ||
		a.Password != password || a.Transport != "TCP" || a.Expires != 300 ||
		a.RandomContactUsername || !a.IsEnabled || !a.DisableVideo ||
		len(a.EnabledAudioCodecs) != 1 || a.EnabledAudioCodecs[0] != "PCMU" {
		t.Fatal("native QR payload did not preserve the expected account settings")
	}
	qr, err := BindingQR(cfg, "test.phone", password, "UDP")
	if err != nil {
		t.Fatal(err)
	}
	encoded, ok := strings.CutPrefix(qr, "data:image/png;base64,")
	if !ok {
		t.Fatal("QR response was not a PNG data URL")
	}
	if _, err := png.Decode(base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded))); err != nil {
		t.Fatal(err)
	}
	if _, err = BindingQR(cfg, "test.phone", "incorrect-password", "UDP"); err == nil {
		t.Fatal("generated QR for incorrect password")
	}
	if _, err = BindingQR(cfg, "test.phone", password, "TLS"); err == nil {
		t.Fatal("generated QR for unsupported transport")
	}
	cfg.Accounts[0].Enabled = false
	if _, err = BindingQR(cfg, "test.phone", password, "UDP"); err == nil {
		t.Fatal("generated QR for disabled account")
	}
}
