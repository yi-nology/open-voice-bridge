package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yi-nology/open-voice-bridge/internal/config"
)

func TestFreefallChecksQuietWhenDisabledAndReportsMissingWhenEnabled(t *testing.T) {
	cfg := config.Default()
	if got := freefallChecks(cfg); len(got) != 0 {
		t.Fatalf("expected no freefall checks when disabled, got %+v", got)
	}

	cfg.Freefall.Enabled = true
	cfg.Freefall.Binary = filepath.Join(t.TempDir(), "nonexistent-freefall")
	got := freefallChecks(cfg)
	if len(got) != 1 || got[0].state != statusWarn || !strings.Contains(got[0].text, "freefall enabled") {
		t.Fatalf("expected warning for missing binary, got %+v", got)
	}

	// With fake freefall + freefall-rtc + FREEFALL_ACCESS_TOKEN, reports ok.
	dir := t.TempDir()
	bin := filepath.Join(dir, "freefall")
	rtc := filepath.Join(dir, "freefall-rtc")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rtc, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FREEFALL_ACCESS_TOKEN", "test-token")
	cfg.Freefall.Binary = bin
	got = freefallChecks(cfg)
	if len(got) != 1 || got[0].state != statusOK {
		t.Fatalf("expected ok check when ready, got %+v", got)
	}
}
