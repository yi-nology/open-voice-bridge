package atvv

import (
	"math"

	"github.com/yi-nology/open-voice-bridge/internal/core"
)

const (
	TxGetCaps   = 0x0A
	TxMicOpen   = 0x0C
	TxMicClose  = 0x0D
	TxMicExtend = 0x0E
)

// Version reports the negotiated ATVV protocol version (e.g. 0x0100 for v1.0).
// Returns 0 before capabilities have been received.
func (s *Session) Version() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// CloseMic marks the active audio stream closed (e.g. after host-initiated
// MIC_CLOSE via D-Bus or frame-timeout watchdog).
func (s *Session) CloseMic() {
	s.mu.Lock()
	s.micOpen = false
	s.accumulator.Reset()
	s.mu.Unlock()
}

// KeepAliveCommand returns the TX payload that resets the remote's hardware
// audio-transfer timeout (typically 15–60 s).
//   - ATVV v1.0+: MIC_EXTEND [0x0E, stream_id] (silent, does not reset stream).
//   - ATVV v0.4:  falls back to MIC_OPEN with the negotiated codec byte.
func (s *Session) KeepAliveCommand() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.version >= 0x0100 {
		return []byte{TxMicExtend, byte(s.lastSession)}
	}
	if s.version > 0 {
		return s.micOpenLocked()
	}
	return nil
}

// MicCloseCommand returns the TX payload that closes the active audio stream.
func (s *Session) MicCloseCommand() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.version >= 0x0100 {
		return []byte{TxMicClose, byte(s.lastSession)}
	}
	return []byte{TxMicClose}
}

// AudioConditioner applies optional gain (dB) and a stateful single-pole IIR
// low-pass filter across BLE notification chunks so packet boundaries never
// introduce step discontinuities. Call Reset() on EventAudioStart.
type AudioConditioner struct {
	gainDB     float64
	lowpassHz  int
	rate       int
	gain       float64
	alpha      float64
	hasPrev    bool
	prevSample float64
}

func NewAudioConditioner(gainDB float64, lowpassHz, rate int) *AudioConditioner {
	if rate <= 0 {
		rate = core.SampleRate
	}
	if lowpassHz >= rate/2 {
		lowpassHz = 0
	}
	gain := 1.0
	if gainDB != 0 {
		gain = math.Pow(10, gainDB/20.0)
	}
	var alpha float64
	if lowpassHz > 0 {
		rc := 1.0 / (2.0 * math.Pi * float64(lowpassHz))
		dt := 1.0 / float64(rate)
		alpha = dt / (rc + dt)
	}
	return &AudioConditioner{
		gainDB:    gainDB,
		lowpassHz: lowpassHz,
		rate:      rate,
		gain:      gain,
		alpha:     alpha,
	}
}

func (c *AudioConditioner) Reset() {
	if c == nil {
		return
	}
	c.hasPrev = false
	c.prevSample = 0
}

func (c *AudioConditioner) Process(samples []int16) []int16 {
	if c == nil || len(samples) == 0 || (c.gainDB == 0 && c.lowpassHz <= 0) {
		return samples
	}
	out := make([]int16, len(samples))
	for i, s := range samples {
		v := float64(s)
		if c.lowpassHz > 0 {
			if !c.hasPrev {
				c.prevSample = v
				c.hasPrev = true
			} else {
				c.prevSample += c.alpha * (v - c.prevSample)
			}
			v = c.prevSample
		}
		v *= c.gain
		if v > 32767 {
			v = 32767
		} else if v < -32768 {
			v = -32768
		}
		out[i] = int16(math.Round(v))
	}
	return out
}

// ConditionSamples applies optional gain (in dB) and a single-pole low-pass
// filter to a standalone PCM16 slice. Default rate is core.SampleRate.
func ConditionSamples(samples []int16, gainDB float64, lowpassHz, rate int) []int16 {
	if len(samples) == 0 || (gainDB == 0 && lowpassHz <= 0) {
		return samples
	}
	return NewAudioConditioner(gainDB, lowpassHz, rate).Process(samples)
}
