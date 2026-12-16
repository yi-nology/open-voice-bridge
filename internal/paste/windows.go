//go:build windows

package paste

import (
	"context"
	"syscall"
	"time"
	"unsafe"
)

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procSendInput        = modUser32.NewProc("SendInput")
	procOpenClipboard    = modUser32.NewProc("OpenClipboard")
	procCloseClipboard   = modUser32.NewProc("CloseClipboard")
	procEmptyClipboard   = modUser32.NewProc("EmptyClipboard")
	procSetClipboardData = modUser32.NewProc("SetClipboardData")
	procGetClipboardData = modUser32.NewProc("GetClipboardData")
	procGlobalAlloc      = modKernel32.NewProc("GlobalAlloc")
	procGlobalFree       = modKernel32.NewProc("GlobalFree")
	procGlobalLock       = modKernel32.NewProc("GlobalLock")
	procGlobalUnlock     = modKernel32.NewProc("GlobalUnlock")
)

const (
	inputKeyboard  = 1
	keyeventfKeyUp = 0x0002
	cfUnicodeText  = 13
	gmemMoveable   = 0x0002
)

type winKeyboardInput struct {
	WVk         uint16
	WScan       uint16
	DwFlags     uint32
	Time        uint32
	DwExtraInfo uintptr
}

// winInput matches Win32 INPUT on 64-bit Windows (type + 24-byte union).
type winInput struct {
	Type     uint32
	_        uint32
	KI       winKeyboardInput
	_padding uint64
}

func sendVKCombo(vks []uint16) error {
	if len(vks) == 0 {
		return nil
	}
	down := make([]winInput, len(vks))
	for i, vk := range vks {
		down[i] = winInput{
			Type: inputKeyboard,
			KI:   winKeyboardInput{WVk: vk},
		}
	}
	up := make([]winInput, len(vks))
	for i, vk := range vks {
		up[i] = winInput{
			Type: inputKeyboard,
			KI:   winKeyboardInput{WVk: vk, DwFlags: keyeventfKeyUp},
		}
	}
	all := append(down, up...)
	procSendInput.Call(
		uintptr(len(all)),
		uintptr(unsafe.Pointer(&all[0])),
		unsafe.Sizeof(winInput{}),
	)
	return nil
}

func sendKey(ctx context.Context, combo string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	vks, ok := windowsKeyCombo(combo)
	if !ok {
		return ErrUnsupported
	}
	return sendVKCombo(vks)
}

func setClipboardText(text string) error {
	// Retry briefly if another app has the clipboard open.
	opened := false
	for i := 0; i < 5; i++ {
		r, _, _ := procOpenClipboard.Call(0)
		if r != 0 {
			opened = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !opened {
		return syscall.EBUSY
	}
	defer procCloseClipboard.Call()

	utf16, err := syscall.UTF16FromString(text)
	if err != nil {
		return err
	}
	byteLen := uintptr(len(utf16) * 2)
	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, byteLen)
	if hMem == 0 {
		return syscall.ENOMEM
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return syscall.EFAULT
	}
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(utf16))
	copy(dst, utf16)
	procGlobalUnlock.Call(hMem)

	procEmptyClipboard.Call()
	r, _, err := procSetClipboardData.Call(cfUnicodeText, hMem)
	if r == 0 {
		procGlobalFree.Call(hMem)
		return err
	}
	return nil
}

func injectBackend(ctx context.Context, text, backend string) error {
	if err := setClipboardText(text); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(25 * time.Millisecond):
	}
	return sendVKCombo([]uint16{vkControl, 'V'})
}
