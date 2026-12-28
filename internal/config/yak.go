package config

import (
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const (
	YakHosted     = "hosted"
	YakSelfHosted = "self_hosted"
	YakFallback   = "fallback"
)

var yakTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_+/-]{32,512}={0,2}$`)
var yakAPIKeyPattern = regexp.MustCompile(`^[\x21-\x7e]{32,256}$`)

func (p YakPush) Provider() string {
	if p.Mode == "" {
		return YakHosted
	}
	return p.Mode
}

func (p YakPush) Ready() bool {
	selfHosted := p.URL != "" && p.APIKey != ""
	switch p.Provider() {
	case YakHosted:
		return p.Token != ""
	case YakSelfHosted:
		return selfHosted
	case YakFallback:
		return selfHosted && p.Token != ""
	}
	return false
}

// YakServerOrigin accepts HTTPS or a literal loopback address over HTTP.
// The server uses a fixed API path and receives its key only at this origin.
func YakServerOrigin(value string) (string, error) {
	bad := errors.New("invalid_yak_server")
	if len(value) > 2048 {
		return "", bad
	}
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
		u.ForceQuery || strings.ContainsAny(value, "?#") || u.RawPath != "" ||
		(u.Path != "" && u.Path != "/") || strings.HasSuffix(u.Host, ":") {
		return "", bad
	}
	if u.Scheme != "https" {
		ip, err := netip.ParseAddr(u.Hostname())
		if u.Scheme != "http" || err != nil || ip.Zone() != "" || !ip.Unmap().IsLoopback() {
			return "", bad
		}
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", bad
		}
	}
	u.Path = ""
	u.Host = strings.ToLower(u.Host)
	return u.String(), nil
}

func (p YakPush) Validate() error {
	switch p.Provider() {
	case YakHosted, YakSelfHosted, YakFallback:
	default:
		return errors.New("invalid_yak_mode")
	}
	if p.Token != "" && !yakTokenPattern.MatchString(p.Token) {
		return errors.New("invalid_yak_token")
	}
	if p.URL != "" {
		if _, err := YakServerOrigin(p.URL); err != nil {
			return err
		}
	}
	if p.APIKey != "" && (p.URL == "" || !yakAPIKeyPattern.MatchString(p.APIKey)) {
		return errors.New("invalid_yak_api_key")
	}
	if p.Enabled && !p.Ready() {
		return errors.New("yak_push_not_configured")
	}
	return nil
}
