package bluez

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestWinRTProtocolAndMACConversion(t *testing.T) {
	v, err := macToUint64("aa:bb:cc:dd:ee:ff")
	if err != nil || v != 0xAABBCCDDEEFF {
		t.Fatalf("macToUint64 = %x err=%v", v, err)
	}
	if got := uint64ToMAC(v); got != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("uint64ToMAC = %q", got)
	}
	if _, err := macToUint64("bad"); err == nil {
		t.Fatal("expected bad MAC error")
	}

	cmd := encodeWinRTWriteTX([]byte{0x0C, 0x00})
	if cmd != "tx 0c00" {
		t.Fatalf("encodeWinRTWriteTX = %q, want tx 0c00", cmd)
	}

	ev, raw, err := parseWinRTLine(`{"type":"audio","data":"0102fe"}`)
	if err != nil || ev.Type != "audio" || !bytes.Equal(raw, []byte{0x01, 0x02, 0xfe}) {
		t.Fatalf("parseWinRTLine(audio) = %+v %v err=%v", ev, hex.EncodeToString(raw), err)
	}

	ev, _, err = parseWinRTLine(`{"type":"disconnected","msg":"link lost"}`)
	if err != nil || ev.Type != "disconnected" || ev.Msg != "link lost" {
		t.Fatalf("parseWinRTLine(disconnected) = %+v err=%v", ev, err)
	}
}
