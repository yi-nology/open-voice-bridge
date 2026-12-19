//go:build windows && (amd64 || arm64)

package paste

// winInput matches Win32 INPUT on 64-bit Windows (40 bytes: 4-byte type +
// 4-byte alignment pad + 32-byte MOUSEINPUT union).
type winInput struct {
	Type uint32
	_    uint32
	KI   winKeyboardInput
	Pad  [16]byte
}
