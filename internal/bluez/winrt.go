package bluez

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// WinRT bridge framing (Go <-> embedded PowerShell WinRT BLE GATT bridge on
// Windows). Kept platform-neutral so parsing and MAC conversions are tested
// on every OS in CI.

type winRTEvent struct {
	Type string `json:"type"` // "ready" | "audio" | "control" | "disconnected" | "error"
	Data string `json:"data,omitempty"`
	Msg  string `json:"msg,omitempty"`
}

type winRTDeviceInfo struct {
	Address   string `json:"address"`
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
	Paired    bool   `json:"paired"`
}

// parseWinRTLine decodes one JSON line emitted by winrt_bridge.ps1.
func parseWinRTLine(line string) (winRTEvent, []byte, error) {
	var ev winRTEvent
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &ev); err != nil {
		return winRTEvent{}, nil, err
	}
	if ev.Type == "audio" || ev.Type == "control" {
		raw, err := hex.DecodeString(strings.TrimSpace(ev.Data))
		if err != nil {
			return winRTEvent{}, nil, fmt.Errorf("decode %s hex: %w", ev.Type, err)
		}
		return ev, raw, nil
	}
	return ev, nil, nil
}

// encodeWinRTWriteTX encodes one ATVV TX characteristic write command for stdin.
func encodeWinRTWriteTX(payload []byte) string {
	return "tx " + hex.EncodeToString(payload)
}

// macToUint64 converts a colon-separated Bluetooth MAC ("AA:BB:CC:DD:EE:FF")
// into the 48-bit integer BluetoothAddress WinRT BluetoothLEDevice expects.
func macToUint64(addr string) (uint64, error) {
	clean := strings.ReplaceAll(strings.TrimSpace(addr), ":", "")
	clean = strings.ReplaceAll(clean, "-", "")
	if len(clean) != 12 {
		return 0, fmt.Errorf("invalid Bluetooth MAC %q", addr)
	}
	return strconv.ParseUint(clean, 16, 64)
}

// uint64ToMAC converts a 48-bit WinRT BluetoothAddress back into "AA:BB:CC:DD:EE:FF".
func uint64ToMAC(v uint64) string {
	raw := fmt.Sprintf("%012X", v&0xFFFFFFFFFFFF)
	return raw[0:2] + ":" + raw[2:4] + ":" + raw[4:6] + ":" + raw[6:8] + ":" + raw[8:10] + ":" + raw[10:12]
}
