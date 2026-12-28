package config

import "testing"

func TestYakServerOrigin(t *testing.T) {
	for input, want := range map[string]string{
		"http://127.0.0.1:8787/": "http://127.0.0.1:8787",
		"http://[::1]:8787":      "http://[::1]:8787",
		"https://Push.Example/":  "https://push.example",
	} {
		got, err := YakServerOrigin(input)
		if err != nil || got != want {
			t.Errorf("YakServerOrigin(%q) = %q, %v", input, got, err)
		}
	}
	for _, input := range []string{
		"file:///tmp/yak", "http://push.example", "http://192.168.1.1:8787", "http://localhost:8787",
		"https://user:secret@push.example", "https://push.example?token=abc",
		"https://push.example/#", "https://push.example/path", "https://push.example:",
		"https://push.example:99999",
	} {
		if _, err := YakServerOrigin(input); err == nil {
			t.Errorf("accepted invalid Yak server origin %q", input)
		}
	}
}
