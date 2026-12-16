//go:build windows

package doctor

import (
	"os/exec"

	"github.com/yi-nology/open-voice-bridge/internal/config"
)

func hostChecks(cfg config.Config) []check {
	var checks []check
	if _, err := exec.LookPath("powershell.exe"); err != nil {
		checks = append(checks, warn("powershell.exe not found (needed for Windows WinRT BLE GATT)",
			"Windows 10/11 ships PowerShell 5.1 with WinRT BluetoothLEDevice"))
	} else {
		checks = append(checks, ok("Windows WinRT BLE bridge (powershell.exe) available"))
	}
	if cfg.ATVV.DBusControl {
		checks = append(checks, warn("atvv.dbus_control is Linux-only (ignored on Windows)", ""))
	}
	return checks
}
