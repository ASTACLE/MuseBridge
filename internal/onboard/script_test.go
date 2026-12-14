package onboard

import (
	"strings"
	"testing"
)

// The generated onboarding texts must send a new Muse into the
// EasyTier Link network, not the disconnected tailnet.
func TestOnboardingTextsEasyTier(t *testing.T) {
	texts := map[string]string{
		"GenerateText": GenerateText("http://10.9.8.1:18080", "tok", "Muse"),
		"ConnectFile":  ConnectFile(),
	}
	for name, s := range texts {
		for _, want := range []string{"EasyTier", "Link", "大阪网关", "组网开关", "gateway"} {
			if !strings.Contains(s, want) {
				t.Fatalf("%s missing %q", name, want)
			}
		}
		// No compiled-in virtual address: the gateway comes from
		// configuration (GenerateText argument / pairing string).
		for _, banned := range []string{"加入我的 Tailscale 尾网", "加入用户的 Tailscale 尾网", "入尾网", "10.0.0.1"} {
			if strings.Contains(s, banned) {
				t.Fatalf("%s must not contain %q", name, banned)
			}
		}
	}
}
