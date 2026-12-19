package config

import (
	"math"

	oeerrors "github.com/oekit/pkg/errors"
)

const (
	DefaultATVVKeepAliveSeconds    = 10
	DefaultATVVFrameTimeoutSeconds = 5
)

// ATVVConfig tunes the Android TV Voice-over-BLE audio pipeline (inspired by
// GetSayAll/ATVVoice): gain, low-pass noise smoothing, hardware-timeout
// keepalive, frame-stall auto-close, and optional Linux session D-Bus control.
type ATVVConfig struct {
	GainDB              float64 `json:"gain_db"`               // 0..30 dB (0 = unity)
	LowpassHz           int     `json:"lowpass_hz"`            // 0 (off) or 1000..7500 Hz
	KeepAliveSeconds    int     `json:"keep_alive_seconds"`    // 0 (off) or 3..60 s; default 10
	FrameTimeoutSeconds int     `json:"frame_timeout_seconds"` // 0 (off) or 2..30 s; default 5
	DBusControl         bool    `json:"dbus_control"`          // export org.xiaoyao.Bridge on session D-Bus (Linux)
}

func DefaultATVV() ATVVConfig {
	return ATVVConfig{
		GainDB:              0,
		LowpassHz:           0,
		KeepAliveSeconds:    DefaultATVVKeepAliveSeconds,
		FrameTimeoutSeconds: DefaultATVVFrameTimeoutSeconds,
	}
}

func (c *Config) normalizeATVV() {
	if math.IsNaN(c.ATVV.GainDB) || math.IsInf(c.ATVV.GainDB, 0) {
		c.ATVV.GainDB = 0
	}
}

// validateATVV runs unconditionally so bad audio or timeout bounds are never
// persisted silently (DOM-08).
func (c Config) validateATVV() error {
	if math.IsNaN(c.ATVV.GainDB) || math.IsInf(c.ATVV.GainDB, 0) || c.ATVV.GainDB < 0 || c.ATVV.GainDB > 30 {
		return oeerrors.Newf("atvv.gain_db must be 0..30, got %v", c.ATVV.GainDB)
	}
	if c.ATVV.LowpassHz != 0 && (c.ATVV.LowpassHz < 1000 || c.ATVV.LowpassHz > 7500) {
		return oeerrors.Newf("atvv.lowpass_hz must be 0 or 1000..7500, got %d", c.ATVV.LowpassHz)
	}
	if c.ATVV.KeepAliveSeconds != 0 && (c.ATVV.KeepAliveSeconds < 3 || c.ATVV.KeepAliveSeconds > 60) {
		return oeerrors.Newf("atvv.keep_alive_seconds must be 0 or 3..60, got %d", c.ATVV.KeepAliveSeconds)
	}
	if c.ATVV.FrameTimeoutSeconds != 0 && (c.ATVV.FrameTimeoutSeconds < 2 || c.ATVV.FrameTimeoutSeconds > 30) {
		return oeerrors.Newf("atvv.frame_timeout_seconds must be 0 or 2..30, got %d", c.ATVV.FrameTimeoutSeconds)
	}
	return nil
}
