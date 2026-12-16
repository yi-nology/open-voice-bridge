package config

import (
	"strings"
	"testing"
)

func TestValidateFreefallEvenWhenDisabled(t *testing.T) {
	cfg := Default()
	cfg.Freefall.Enabled = false

	badMode := cfg
	badMode.Freefall.Mode = "plan9"
	if err := badMode.Validate(); err == nil {
		t.Fatal("expected invalid freefall.mode to fail even when disabled (DOM-08)")
	}

	badTimeout := cfg
	badTimeout.Freefall.TimeoutSeconds = -5
	if err := badTimeout.Validate(); err == nil {
		t.Fatal("expected negative freefall.timeout_seconds to fail")
	}

	badPrefix := cfg
	badPrefix.Freefall.CommandPrefix = "bad\nprefix"
	if err := badPrefix.Validate(); err == nil {
		t.Fatal("expected control character in freefall.command_prefix to fail")
	}
}

func TestLintUnknownFreefallKeys(t *testing.T) {
	valid := `{"address":"AA:BB:CC:DD:EE:FF","freefall":{"enabled":true,"binary":"freefall","mode":"linux","unknown_flag":1}}`
	got := LintUnknown([]byte(valid))
	if len(got) != 1 || got[0] != "freefall.unknown_flag" {
		t.Fatalf("LintUnknown = %v, want [freefall.unknown_flag]", got)
	}

	clean := `{"address":"AA:BB:CC:DD:EE:FF","freefall":{"enabled":true,"binary":"freefall","mode":"linux","overlay":false}}`
	if got := LintUnknown([]byte(clean)); len(got) != 0 {
		t.Fatalf("LintUnknown(clean) = %v, want empty", got)
	}
}

func TestCloneCopiesFreefallOverlay(t *testing.T) {
	cfg := Default()
	cloned := cfg.Clone()
	*cloned.Freefall.Overlay = false
	if !cfg.Freefall.OverlayEnabled() || cloned.Freefall.OverlayEnabled() {
		t.Fatalf("Clone shared Freefall.Overlay pointer: orig=%v cloned=%v", cfg.Freefall.OverlayEnabled(), cloned.Freefall.OverlayEnabled())
	}
	if !strings.EqualFold(cfg.Freefall.Mode, DefaultFreefallMode) {
		t.Fatalf("unexpected default mode %q", cfg.Freefall.Mode)
	}
}
