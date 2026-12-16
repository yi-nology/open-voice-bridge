package freefall

import (
	"os/exec"

	"github.com/yi-nology/open-voice-bridge/internal/config"
	"github.com/yi-nology/open-voice-bridge/internal/core"
)

func newManagerWithScript(cfg config.FreefallConfig, emit func(core.FreefallEvent), script string) *Manager {
	return NewWithCommandBuilder(cfg, emit, func(_ config.FreefallConfig, _ string) *exec.Cmd {
		return exec.Command("sh", "-c", script)
	})
}
