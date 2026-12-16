package runtime

import (
	"os/exec"
	"runtime"
	"strings"
)

func windowsAutostartEnabled() bool {
	if runtime.GOOS != "windows" {
		return false
	}
	out, err := exec.Command("reg", "query", `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, "/v", "xiaoyao").CombinedOutput()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), "xiaoyao")
}
