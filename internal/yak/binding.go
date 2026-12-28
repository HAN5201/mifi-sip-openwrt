package yak

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"strconv"

	"github.com/kanoqwq/e5-sip-gateway/internal/config"
	qrcode "github.com/skip2/go-qrcode"
)

type binding struct {
	Type    string         `json:"type"`
	Version int            `json:"version"`
	Account map[string]any `json:"account"`
}

func bindingPayload(cfg config.Config, username, password, transport string) ([]byte, error) {
	if !cfg.Enabled {
		return nil, errors.New("provisioning_unavailable")
	}
	if transport != "UDP" && transport != "TCP" {
		return nil, errors.New("invalid_yak_transport")
	}
	if len(password) < 12 || len(password) > 128 {
		return nil, errors.New("yak_password_mismatch")
	}
	matched := false
	for _, account := range cfg.Accounts {
		if account.Username == username && account.Enabled {
			matched = subtle.ConstantTimeCompare([]byte(account.Password), []byte(password)) == 1
			break
		}
	}
	if !matched {
		return nil, errors.New("yak_password_mismatch")
	}
	host, portText, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return nil, errors.New("provisioning_unavailable")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return nil, errors.New("provisioning_unavailable")
	}
	if cfg.AdvertiseIP != "" {
		host = cfg.AdvertiseIP
	}
	// This native import format embeds the SIP password. Unlike Linphone's
	// provisioning URL, an image retained by the recipient cannot be revoked.
	return json.Marshal(binding{
		Type: "yakphone.sip-account", Version: 1,
		Account: map[string]any{
			"name": username, "displayName": username, "server": host, "port": port,
			"transport": transport, "username": username, "password": password,
			"expires": 300, "isEnabled": true, "randomContactUsername": false,
			"dtmfMode": "auto", "customSIPHeaders": []string{}, "srtpMode": "none",
			"disableVideo": true, "enabledAudioCodecs": []string{"PCMU"},
			"outboundProxy": nil, "outboundProxy2": nil, "mediaNATMode": "auto",
			"stunServer": nil, "turnServer": nil, "turnUsername": nil, "turnPassword": nil,
			"forceRelayOnWifi": false, "callerIDMode": "default",
			"callerIDHeader": "p_preferred_identity", "preferredIdentity": nil,
			"clientCertPEM": nil, "caCertPEM": nil,
		},
	})
}

func BindingQR(cfg config.Config, username, password, transport string) (string, error) {
	payload, err := bindingPayload(cfg, username, password, transport)
	if err != nil {
		return "", err
	}
	png, err := qrcode.Encode(string(payload), qrcode.Medium, -5)
	if err != nil {
		return "", errors.New("provisioning_unavailable")
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png), nil
}
