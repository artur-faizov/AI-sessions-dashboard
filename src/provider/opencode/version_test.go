package opencode

import "testing"

func TestCaptureSupported(t *testing.T) {
	for v, want := range map[string]bool{
		"2.5.1": true, "v2.0.0": true, "10.1": true,
		"1.14.3": false, "v1.0": false, "0.9": false, "": false, "latest": false,
	} {
		if got := captureSupported(v); got != want {
			t.Errorf("captureSupported(%q) = %v, want %v", v, got, want)
		}
	}
}
