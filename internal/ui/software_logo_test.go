package ui

import (
	"crypto/sha256"
	"testing"

	"guixu/internal/spec"
)

func TestSoftwareLogoCoverage(t *testing.T) {
	for _, app := range spec.All() {
		if _, ok := softwareLogos[app.ID]; !ok {
			t.Errorf("catalog entry %q has no artwork", app.ID)
		}
	}
	seen := make(map[[32]byte]string)
	for _, id := range []string{"quickwheel", "nettest", "speedtest", "lan", "publicip", "wifi", "portkill", "portscan", "sysinfo", "envcheck", spec.FeatureAICLI, spec.FeatureTerminal, "frpc", "wsl"} {
		bitmap, ok := softwareLogos[id]
		if !ok {
			t.Errorf("%s: missing feature pictogram", id)
			continue
		}
		hash := sha256.Sum256(bitmap.Pix)
		if other, exists := seen[hash]; exists {
			t.Errorf("%s and %s display identical artwork", id, other)
		}
		seen[hash] = id
	}
}
