package freefall

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/yi-nology/open-voice-bridge/internal/config"
	"github.com/yi-nology/open-voice-bridge/internal/core"
)

// Check inspects the local host for the freefall binary, its sibling
// freefall-rtc worker, and Codex credential presence (without ever reading or
// logging secret contents).
func Check(cfg config.FreefallConfig) core.FreefallCheckView {
	binary := strings.TrimSpace(cfg.Binary)
	if binary == "" {
		binary = config.DefaultFreefallBinary
	}
	view := core.FreefallCheckView{
		Binary: binary,
	}

	resolved, err := resolveBinary(binary)
	if err != nil {
		view.Detail = "未找到 " + binary + "，请先安装 colonelpanic8/freefall 并确保 freefall 与 freefall-rtc 在同一目录"
	} else {
		view.ResolvedBinary = resolved
		view.BinaryOK = true
		rtcName := "freefall-rtc"
		if runtime.GOOS == "windows" {
			rtcName = "freefall-rtc.exe"
		}
		sibling := filepath.Join(filepath.Dir(resolved), rtcName)
		if isExecutableFile(sibling) {
			view.RTCSibling = sibling
			view.RTCOK = true
		} else if p, lookErr := exec.LookPath(rtcName); lookErr == nil {
			view.RTCSibling = p
			view.RTCOK = true
		} else {
			view.Detail = "找到 freefall，但未找到同目录的 " + rtcName + "（解压发布包时请保持两个二进制同目录且具备可执行权限）"
		}
	}

	view.AuthOK, view.AuthSource = checkCodexAuth()
	view.OK = view.BinaryOK && view.RTCOK && view.AuthOK
	if view.OK {
		view.Detail = "freefall 运行环境与 Codex 凭据已就绪"
	} else if view.Detail == "" {
		view.Detail = "未检测到 Skydive/Codex 凭据；请先运行 freefall --login 或配置 FREEFALL_ACCESS_TOKEN"
	}
	return view
}

func resolveBinary(binary string) (string, error) {
	if strings.ContainsRune(binary, filepath.Separator) || strings.HasPrefix(binary, "~") {
		expanded := ExpandHome(binary)
		return exec.LookPath(expanded)
	}
	return exec.LookPath(binary)
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

// checkCodexAuth checks only for existence of credentials, never reading the
// token payload (SEC-02).
func checkCodexAuth() (bool, string) {
	if strings.TrimSpace(os.Getenv("FREEFALL_ACCESS_TOKEN")) != "" {
		return true, "FREEFALL_ACCESS_TOKEN"
	}
	if codexHome := strings.TrimSpace(os.Getenv("CODEX_HOME")); codexHome != "" {
		if info, err := os.Stat(filepath.Join(codexHome, "auth.json")); err == nil && !info.IsDir() {
			return true, "CODEX_HOME/auth.json"
		}
		return false, ""
	}
	if home, err := os.UserHomeDir(); err == nil {
		if info, err := os.Stat(filepath.Join(home, ".codex", "auth.json")); err == nil && !info.IsDir() {
			return true, "~/.codex/auth.json"
		}
	}
	return false, ""
}
