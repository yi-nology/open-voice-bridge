//go:build windows && 386

package paste

// winInput matches Win32 INPUT on 32-bit Windows (28 bytes: 4-byte type +
// 24-byte MOUSEINPUT union, 4-byte alignment).
type winInput struct {
	Type uint32
	KI   winKeyboardInput
	Pad  [12]byte
}
