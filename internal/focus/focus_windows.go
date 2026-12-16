//go:build windows

package focus

import (
	"syscall"
	"unsafe"
)

var (
	user32            = syscall.NewLazyDLL("user32.dll")
	procGetForeground = user32.NewProc("GetForegroundWindow")
	procGetClassNameW = user32.NewProc("GetClassNameW")
)

// ActiveClass returns the Win32 window class name (e.g. "Chrome_WidgetWin_1",
// "WeChatMainWndForPC", "CASCADIA_HOSTING_WINDOW_CLASS") of the currently
// focused window so app-aware rewrite (S5) and per-app dictionary rules work
// natively on Windows.
func ActiveClass() (string, error) {
	hwnd, _, _ := procGetForeground.Call()
	if hwnd == 0 {
		return "", nil
	}
	var buf [256]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return "", nil
	}
	return syscall.UTF16ToString(buf[:n]), nil
}
