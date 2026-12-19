package atvv

import "testing"

func TestKeepAliveAndMicCloseCommandsByVersion(t *testing.T) {
	// Before caps arrive: keepalive is nil, close sends v0.4/v1.0 minimal close.
	s := NewSession()
	if cmd := s.KeepAliveCommand(); cmd != nil {
		t.Fatalf("KeepAlive before caps = %v, want nil", cmd)
	}
	if cmd := s.MicCloseCommand(); len(cmd) != 1 || cmd[0] != TxMicClose {
		t.Fatalf("MicClose before caps = %v, want [0x0D]", cmd)
	}

	// ATVV v1.0: MIC_EXTEND [0x0E, stream_id] and MIC_CLOSE [0x0D, stream_id].
	if ev := s.HandleControl([]byte{0x0B, 0x01, 0x00, 0x02, 0x03, 0x00, 0x78, 0x00, 0x00}); ev != EventCaps {
		t.Fatalf("v1.0 caps event = %s", ev)
	}
	if ev := s.HandleControl([]byte{0x04, 0x00, 0x02, 0x07}); ev != EventAudioStart {
		t.Fatalf("v1.0 start event = %s", ev)
	}
	ka := s.KeepAliveCommand()
	if len(ka) != 2 || ka[0] != TxMicExtend || ka[1] != 0x07 {
		t.Fatalf("v1.0 KeepAlive = %x, want [0e 07]", ka)
	}
	cl := s.MicCloseCommand()
	if len(cl) != 2 || cl[0] != TxMicClose || cl[1] != 0x07 {
		t.Fatalf("v1.0 MicClose = %x, want [0d 07]", cl)
	}

	// ATVV v0.4: keepalive falls back to MIC_OPEN with negotiated codec byte.
	s04 := NewSession()
	if ev := s04.HandleControl([]byte{0x0B, 0x00, 0x04, 0x00, 0x02, 0x00, 0x78, 0x00, 0x00}); ev != EventCaps {
		t.Fatalf("v0.4 caps event = %s", ev)
	}
	ka04 := s04.KeepAliveCommand()
	if len(ka04) != 3 || ka04[0] != TxMicOpen || ka04[2] != 0x02 {
		t.Fatalf("v0.4 KeepAlive = %x, want [0c 00 02]", ka04)
	}
	cl04 := s04.MicCloseCommand()
	if len(cl04) != 1 || cl04[0] != TxMicClose {
		t.Fatalf("v0.4 MicClose = %x, want [0x0D]", cl04)
	}
}

func TestConditionSamplesGainAndLowpass(t *testing.T) {
	input := []int16{1000, 2000, 4000, 8000, 20000, 30000}

	// Zero gain and zero lowpass returns the original slice unchanged.
	same := ConditionSamples(input, 0, 0, 16000)
	if &same[0] != &input[0] {
		t.Fatal("zero conditioning must not allocate")
	}

	// +6 dB approximately doubles amplitude and clamps at 32767.
	boosted := ConditionSamples(input, 6.0206, 0, 16000)
	if boosted[0] < 1950 || boosted[0] > 2050 {
		t.Fatalf("boosted[0] = %d, want ~2000", boosted[0])
	}
	if boosted[5] != 32767 {
		t.Fatalf("boosted[5] = %d, want clamped 32767", boosted[5])
	}

	// Lowpass smooths a sharp impulse relative to raw signal.
	lp := ConditionSamples(input, 0, 2000, 16000)
	if lp[3] >= input[3] {
		t.Fatalf("lowpass did not attenuate step: lp[3]=%d raw[3]=%d", lp[3], input[3])
	}
}
