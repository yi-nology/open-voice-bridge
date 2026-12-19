package config

import (
	"strings"
	"unicode/utf8"

	oeerrors "github.com/oekit/pkg/errors"
)

const (
	DefaultFreefallBinary  = "freefall"
	DefaultFreefallMode    = "linux"
	DefaultFreefallTimeout = 120
	DefaultFreefallPrefix  = "小遥助手"
)

// FreefallConfig configures the optional external CLI bridge to
// colonelpanic8/freefall (OpenAI Skydive desktop client in --interactive mode).
type FreefallConfig struct {
	Enabled        bool   `json:"enabled"`
	Binary         string `json:"binary"`
	Mode           string `json:"mode"` // linux | windows | android | sandbox
	Context        string `json:"context"`
	TimeoutSeconds int    `json:"timeout_seconds"` // 0 = no --timeout flag
	PlayAudio      bool   `json:"play_audio"`
	Overlay        *bool  `json:"overlay,omitempty"` // nil means true; false passes --no-overlay
	CommandPrefix  string `json:"command_prefix"`    // empty disables voice-prefix routing
}

// DefaultFreefall returns the opt-in defaults for the Freefall CLI bridge.
func DefaultFreefall() FreefallConfig {
	overlay := true
	return FreefallConfig{
		Enabled:        false,
		Binary:         DefaultFreefallBinary,
		Mode:           DefaultFreefallMode,
		TimeoutSeconds: DefaultFreefallTimeout,
		Overlay:        &overlay,
		CommandPrefix:  DefaultFreefallPrefix,
	}
}

// OverlayEnabled reports whether desktop ink overlays stay active (default true).
func (c FreefallConfig) OverlayEnabled() bool {
	if c.Overlay == nil {
		return true
	}
	return *c.Overlay
}

// NormalizeFreefall applies canonical defaults onto a copy-friendly receiver.
func (c *Config) NormalizeFreefall() {
	c.normalizeFreefall()
}

func (c *Config) normalizeFreefall() {
	c.Freefall.Binary = strings.TrimSpace(c.Freefall.Binary)
	if c.Freefall.Binary == "" {
		c.Freefall.Binary = DefaultFreefallBinary
	}
	c.Freefall.Mode = strings.ToLower(strings.TrimSpace(c.Freefall.Mode))
	if c.Freefall.Mode == "" {
		c.Freefall.Mode = DefaultFreefallMode
	}
	if c.Freefall.Overlay == nil {
		overlay := true
		c.Freefall.Overlay = &overlay
	}
}

// validateFreefall runs even when freefall.enabled is false (DOM-08): an
// invalid mode or timeout must never be saved silently only to fail later.
func (c Config) validateFreefall() error {
	bin := strings.TrimSpace(c.Freefall.Binary)
	if bin == "" {
		return oeerrors.New("freefall.binary is required")
	}
	if hasControlChar(bin) || utf8.RuneCountInString(bin) > 256 {
		return oeerrors.New("freefall.binary contains invalid characters or is too long")
	}
	switch strings.ToLower(strings.TrimSpace(c.Freefall.Mode)) {
	case "linux", "windows", "android", "sandbox":
	default:
		return oeerrors.Newf("freefall.mode must be linux, windows, android, or sandbox, got %q", c.Freefall.Mode)
	}
	if c.Freefall.TimeoutSeconds < 0 || c.Freefall.TimeoutSeconds > 3600 {
		return oeerrors.Newf("freefall.timeout_seconds must be 0..3600, got %d", c.Freefall.TimeoutSeconds)
	}
	prefix := strings.TrimSpace(c.Freefall.CommandPrefix)
	if utf8.RuneCountInString(prefix) > 64 || hasControlChar(prefix) {
		return oeerrors.New("freefall.command_prefix must be at most 64 printable characters")
	}
	if utf8.RuneCountInString(c.Freefall.Context) > 4096 || strings.ContainsRune(c.Freefall.Context, 0) {
		return oeerrors.New("freefall.context must be at most 4096 characters without NUL")
	}
	return nil
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}
