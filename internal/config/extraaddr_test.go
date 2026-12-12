package config

import "testing"

func TestExtraAddrValidation(t *testing.T) {
	cases := map[string]string{
		"10.0.0.1:18080":    "10.0.0.1:18080",
		"192.168.1.5:18080": "192.168.1.5:18080",
		"127.0.0.1:18080":   "127.0.0.1:18080",
		"8.8.8.8:18080":     "",
		"0.0.0.0:18080":     "",
		"10.0.0.1:80":       "",
		"garbage":           "",
		"":                  "",
	}
	for in, want := range cases {
		t.Setenv("MUSEBRIDGE_EXTRA_ADDR", in)
		if got := ExtraAddr(); got != want {
			t.Errorf("ExtraAddr(%q)=%q want %q", in, got, want)
		}
	}
}
