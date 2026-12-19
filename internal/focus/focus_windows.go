//go:build windows

package focus

import (
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	user32            = syscall.NewLazyDLL("user32.dll")
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	procGetForeground = user32.NewProc("GetForegroundWindow")
	procGetClassNameW = user32.NewProc("GetClassNameW")
	procGetWindowPID  = user32.NewProc("GetWindowThreadProcessId")
	procOpenProcess   = kernel32.NewProc("OpenProcess")
	procQueryProcName = kernel32.NewProc("QueryFullProcessImageNameW")
	procCloseHandle   = kernel32.NewProc("CloseHandle")
)

const processQueryLimitedInfo = 0x1000

// ActiveClass returns a composite "<processExe> <win32Class>" label (e.g.
// "code.exe Chrome_WidgetWin_1") so Electron/Chromium apps sharing the same
// Win32 class can still be distinguished by app_rules and per-app dictionary.
func ActiveClass() (string, error) {
	hwnd, _, _ := procGetForeground.Call()
	if hwnd == 0 {
		return "", nil
	}
	var clsBuf [256]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&clsBuf[0])), uintptr(len(clsBuf)))
	cls := ""
	if n > 0 {
		cls = syscall.UTF16ToString(clsBuf[:n])
	}
	exe := foregroundProcessBaseName(hwnd)
	switch {
	case exe != "" && cls != "":
		return strings.ToLower(exe + " " + cls), nil
	case exe != "":
		return strings.ToLower(exe), nil
	default:
		return cls, nil
	}
}

func foregroundProcessBaseName(hwnd uintptr) string {
	var pid uint32
	procGetWindowPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return ""
	}
	hProc, _, _ := procOpenProcess.Call(processQueryLimitedInfo, 0, uintptr(pid))
	if hProc == 0 {
		return ""
	}
	defer procCloseHandle.Call(hProc)
	var buf [512]uint16
	size := uint32(len(buf))
	r, _, _ := procQueryProcName.Call(
		hProc,
		0,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if r == 0 || size == 0 {
		return ""
	}
	full := syscall.UTF16ToString(buf[:size])
	base := filepath.Base(full)
	return strings.TrimSuffix(strings.ToLower(base), ".exe")
}
