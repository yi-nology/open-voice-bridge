// Package freefall manages the optional external CLI session to
// colonelpanic8/freefall (OpenAI Skydive client in --interactive stdio mode).
package freefall

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/yi-nology/open-voice-bridge/internal/config"
)

// LineEvent is one parsed stdout marker emitted by `freefall --interactive`.
type LineEvent struct {
	Kind   string // "state" | "reply" | "clear" | "action" | "done"
	Text   string
	Detail string
}

// ParseLine translates one stdout line from freefall --interactive into a
// typed event. Unknown informational lines return false and are ignored.
func ParseLine(raw string) (LineEvent, bool) {
	line := strings.TrimSpace(raw)
	switch {
	case line == "":
		return LineEvent{}, false
	case strings.HasPrefix(line, "[READY]"):
		return LineEvent{Kind: "state", Text: "已就绪"}, true
	case strings.HasPrefix(line, "[SKYDIVE TEXT]"):
		text := strings.TrimSpace(strings.TrimPrefix(line, "[SKYDIVE TEXT]"))
		return LineEvent{Kind: "reply", Text: text}, true
	case line == "[SKYDIVE CLEAR]":
		return LineEvent{Kind: "clear"}, true
	case strings.HasPrefix(line, "[ACTION]"):
		summary := strings.TrimSpace(strings.TrimPrefix(line, "[ACTION]"))
		return LineEvent{Kind: "action", Text: summary}, true
	case strings.HasPrefix(line, "[DONE]"):
		msg := strings.TrimSpace(strings.TrimPrefix(line, "[DONE]"))
		return LineEvent{Kind: "done", Text: msg}, true
	case strings.HasPrefix(line, "[TIMEOUT]"):
		msg := strings.TrimSpace(strings.TrimPrefix(line, "[TIMEOUT]"))
		return LineEvent{Kind: "done", Text: msg}, true
	case strings.HasPrefix(line, "[DISCONNECTED]"):
		reason := strings.TrimSpace(strings.TrimPrefix(line, "[DISCONNECTED]"))
		return LineEvent{Kind: "done", Text: "会话已断开", Detail: reason}, true
	default:
		return LineEvent{}, false
	}
}

// sanitizeInstruction collapses embedded CR/LF into single spaces so multi-line
// user input can never inject extra slash commands (/quit, /overlay) onto
// freefall --interactive's line-delimited stdin.
func sanitizeInstruction(text string) string {
	fields := strings.Fields(text)
	return strings.Join(fields, " ")
}

// ParseVoiceCommand checks whether an utterance starts with the configured
// Freefall prefix (e.g. "小遥助手") and classifies the command:
//   - action "stop": stop the active session ("退出", "停止", "关闭", "")
//   - action "clear": clear desktop overlay ("清屏", "清除标注")
//   - action "send": forward arg to Freefall (auto-starting if idle)
func ParseVoiceCommand(text, prefix string) (action, arg string, matched bool) {
	p := strings.TrimSpace(prefix)
	if p == "" {
		return "", "", false
	}
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, p) {
		return "", "", false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, p))
	rest = strings.TrimLeft(rest, " \t:：,，。！!?？")
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(rest) {
	case "", "退出", "结束", "停止", "关闭", "stop":
		return "stop", "", true
	case "清屏", "清除标注", "clear":
		return "clear", "", true
	default:
		return "send", sanitizeInstruction(rest), true
	}
}

// ExpandHome resolves a leading ~/ or ~\ against the current user's home directory.
func ExpandHome(path string) string {
	if path == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return path
	}
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[2:])
		}
	}
	return path
}

// BuildArgs constructs the CLI arguments passed to freefall in --interactive
// text mode (without its own wake word so xiaoyao owns voice capture).
func BuildArgs(cfg config.FreefallConfig, prompt string) []string {
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" {
		mode = config.DefaultFreefallMode
	}
	args := []string{
		"--mode", mode,
		"--interactive",
		"--no-wake-word",
	}
	if cfg.TimeoutSeconds > 0 {
		args = append(args, "--timeout", itoa(cfg.TimeoutSeconds))
	}
	if ctx := strings.TrimSpace(cfg.Context); ctx != "" {
		args = append(args, "--context", ctx)
	}
	if cfg.PlayAudio {
		args = append(args, "--play-audio")
	}
	if !cfg.OverlayEnabled() {
		args = append(args, "--no-overlay")
	}
	if p := sanitizeInstruction(prompt); p != "" {
		args = append(args, "--prompt", p)
	}
	return args
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}
