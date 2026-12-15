package opencode

import (
	"strings"
	"testing"
)

func TestCaptureSupported(t *testing.T) {
	for v, want := range map[string]bool{
		"2.5.1": true, "v2.0.0": true, "10.1": true,
		"1.14.3": true, "1.18.31": true, "1.3.0": true, "v1.3": true,
		"1.2.9": false, "1.2": false, "v1.0": false, "1.0.0": false,
		"0.9": false, "": false, "latest": false,
	} {
		if got := captureSupported(v); got != want {
			t.Errorf("captureSupported(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestCaptureRunFlags(t *testing.T) {
	for v, want := range map[string]string{
		"2.5.1": "--standalone --archived", "v2.0.0": "--standalone --archived",
		"1.18.31": "", "v1.0": "",
	} {
		if got := strings.Join(captureRunFlags(v), " "); got != want {
			t.Errorf("captureRunFlags(%q) = %q, want %q", v, got, want)
		}
	}
}
