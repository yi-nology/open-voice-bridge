package atvv

import "math"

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

// KeepAliveCommand returns the TX payload that resets the remote's hardware
// audio-transfer timeout (typically 15–60 s).
//   - ATVV v1.0+: MIC_EXTEND [0x0E, stream_id] (silent, does not reset stream).
//   - ATVV v0.4:  falls back to MIC_OPEN because v0.4 has no MIC_EXTEND.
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

// ConditionSamples applies optional gain (in dB) and a single-pole low-pass
// filter to decoded PCM16 samples. Zero gain and zero lowpassHz return samples
// unchanged with zero allocations.
func ConditionSamples(samples []int16, gainDB float64, lowpassHz, rate int) []int16 {
	if len(samples) == 0 || (gainDB == 0 && lowpassHz <= 0) {
		return samples
	}
	if rate <= 0 {
		rate = 8000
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
	out := make([]int16, len(samples))
	var prev float64
	for i, s := range samples {
		v := float64(s)
		if lowpassHz > 0 {
			if i == 0 {
				prev = v
			} else {
				prev += alpha * (v - prev)
			}
			v = prev
		}
		v *= gain
		if v > 32767 {
			v = 32767
		} else if v < -32768 {
			v = -32768
		}
		out[i] = int16(math.Round(v))
	}
	return out
}
