package freefall

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oekit/logx"

	"github.com/yi-nology/open-voice-bridge/internal/config"
	"github.com/yi-nology/open-voice-bridge/internal/core"
)

func TestParseLine(t *testing.T) {
	cases := []struct {
		line string
		ok   bool
		kind string
		text string
	}{
		{"[READY] Enter an instruction", true, "state", "已就绪"},
		{"[SKYDIVE TEXT] 点击右上角的保存按钮", true, "reply", "点击右上角的保存按钮"},
		{"[SKYDIVE CLEAR]", true, "clear", ""},
		{"[ACTION] clicked (420, 180)", true, "action", "clicked (420, 180)"},
		{"[DONE] Session ended by model", true, "done", "Session ended by model"},
		{"[TIMEOUT] Reached 120s", true, "done", "Reached 120s"},
		{"[DISCONNECTED] channel closed", true, "done", "会话已断开"},
		{"some debug log line", false, "", ""},
		{"", false, "", ""},
	}
	for _, tc := range cases {
		got, ok := ParseLine(tc.line)
		if ok != tc.ok || got.Kind != tc.kind || got.Text != tc.text {
			t.Errorf("ParseLine(%q) = (%+v, %v), want ok=%v kind=%q text=%q", tc.line, got, ok, tc.ok, tc.kind, tc.text)
		}
	}
}

func TestParseVoiceCommand(t *testing.T) {
	cases := []struct {
		text    string
		prefix  string
		matched bool
		action  string
		arg     string
	}{
		{"小遥助手，帮我打开浏览器", "小遥助手", true, "send", "帮我打开浏览器"},
		{"小遥助手: 检查当前页面", "小遥助手", true, "send", "检查当前页面"},
		{"小遥助手，退出", "小遥助手", true, "stop", ""},
		{"小遥助手", "小遥助手", true, "stop", ""},
		{"小遥助手：清屏", "小遥助手", true, "clear", ""},
		{"帮我打开浏览器", "小遥助手", false, "", ""},
		{"小遥助手，打开浏览器", "", false, "", ""},
	}
	for _, tc := range cases {
		action, arg, matched := ParseVoiceCommand(tc.text, tc.prefix)
		if matched != tc.matched || action != tc.action || arg != tc.arg {
			t.Errorf("ParseVoiceCommand(%q, %q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.text, tc.prefix, action, arg, matched, tc.action, tc.arg, tc.matched)
		}
	}
}

func TestBuildArgs(t *testing.T) {
	overlayFalse := false
	cfg := config.FreefallConfig{
		Enabled:        true,
		Binary:         "freefall",
		Mode:           "linux",
		Context:        "保持简短",
		TimeoutSeconds: 90,
		PlayAudio:      true,
		Overlay:        &overlayFalse,
	}
	got := BuildArgs(cfg, "打开设置")
	want := []string{
		"--mode", "linux",
		"--interactive",
		"--no-wake-word",
		"--timeout", "90",
		"--context", "保持简短",
		"--play-audio",
		"--no-overlay",
		"--prompt", "打开设置",
	}
	if !slicesEqual(got, want) {
		t.Fatalf("BuildArgs =\n  %q\nwant\n  %q", got, want)
	}

	cfgZero := config.FreefallConfig{Enabled: true, Mode: "sandbox", TimeoutSeconds: 0}
	gotZero := BuildArgs(cfgZero, "")
	wantZero := []string{"--mode", "sandbox", "--interactive", "--no-wake-word"}
	if !slicesEqual(gotZero, wantZero) {
		t.Fatalf("BuildArgs(zero timeout) = %q, want %q", gotZero, wantZero)
	}
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestCheckFindsBinaryRTCAndAuth(t *testing.T) {
	dir := t.TempDir()
	fakeBin := filepath.Join(dir, "freefall")
	fakeRTC := filepath.Join(dir, "freefall-rtc")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fakeRTC, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FREEFALL_ACCESS_TOKEN", "super-secret-test-token-xyz")

	res := Check(config.FreefallConfig{Binary: fakeBin, Mode: "linux"})
	if !res.OK || !res.BinaryOK || !res.RTCOK || !res.AuthOK {
		t.Fatalf("expected all checks ok, got %+v", res)
	}
	if res.AuthSource != "FREEFALL_ACCESS_TOKEN" {
		t.Fatalf("auth source = %q", res.AuthSource)
	}
	if strings.Contains(res.Detail, "super-secret") || strings.Contains(res.AuthSource, "super-secret") {
		t.Fatalf("check view leaked credential: %+v", res)
	}

	if err := os.Remove(fakeRTC); err != nil {
		t.Fatal(err)
	}
	resNoRTC := Check(config.FreefallConfig{Binary: fakeBin, Mode: "linux"})
	if resNoRTC.OK || !resNoRTC.BinaryOK || resNoRTC.RTCOK {
		t.Fatalf("expected RTCOK=false when sibling missing, got %+v", resNoRTC)
	}
}

// TestHelperFreefallProcess acts as a deterministic cross-platform stand-in for
// `freefall --interactive` when ICODE_TEST_FREEFALL_HELPER=1.
func TestHelperFreefallProcess(t *testing.T) {
	mode := os.Getenv("ICODE_TEST_FREEFALL_HELPER")
	if mode == "" {
		return
	}
	if mode == "crash" {
		_, _ = fmt.Fprintln(os.Stderr, "skydive auth token missing")
		os.Exit(1)
	}
	_, _ = fmt.Fprintln(os.Stdout, "[READY] Enter an instruction")
	if prompt := os.Getenv("ICODE_TEST_FREEFALL_PROMPT"); prompt != "" {
		_, _ = fmt.Fprintf(os.Stdout, "[SKYDIVE TEXT] 回复:%s\n", prompt)
	}
	buf := make([]byte, 1024)
	var acc string
	for {
		n, err := os.Stdin.Read(buf)
		if n > 0 {
			acc += string(buf[:n])
			for {
				idx := strings.IndexByte(acc, '\n')
				if idx < 0 {
					break
				}
				line := strings.TrimSpace(acc[:idx])
				acc = acc[idx+1:]
				switch {
				case line == "/quit":
					_, _ = fmt.Fprintln(os.Stdout, "[DISCONNECTED] user quit")
					os.Exit(0)
				case line == "/clear":
					_, _ = fmt.Fprintln(os.Stdout, "[SKYDIVE CLEAR]")
				case strings.HasPrefix(line, "/overlay"):
					_, _ = fmt.Fprintf(os.Stdout, "[ACTION] %s\n", line)
				case line != "":
					_, _ = fmt.Fprintf(os.Stdout, "[SKYDIVE TEXT] 回复:%s\n", line)
				}
			}
		}
		if err == io.EOF {
			return
		}
		if err != nil {
			os.Exit(2)
		}
	}
}

func newHelperManager(cfg config.FreefallConfig, emit func(core.FreefallEvent), helperMode string, capturedPrompt *string) *Manager {
	return NewWithCommandBuilder(cfg, emit, func(c config.FreefallConfig, prompt string) *exec.Cmd {
		if capturedPrompt != nil {
			*capturedPrompt = prompt
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperFreefallProcess$")
		env := append(os.Environ(), "ICODE_TEST_FREEFALL_HELPER="+helperMode)
		if prompt != "" {
			env = append(env, "ICODE_TEST_FREEFALL_PROMPT="+prompt)
		}
		cmd.Env = env
		return cmd
	})
}

type captureHandler struct {
	mu   sync.Mutex
	body strings.Builder
}

func (h *captureHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *captureHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.body.WriteString(r.Message)
	r.Attrs(func(a slog.Attr) bool {
		fmt.Fprintf(&h.body, " %s=%v", a.Key, a.Value.Any())
		return true
	})
	h.body.WriteByte('\n')
	return nil
}

func (h *captureHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *captureHandler) WithGroup(string) slog.Handler      { return h }
func (h *captureHandler) String() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.body.String()
}

func TestManagerProcessLifecycleAndPrivacy(t *testing.T) {
	// Capture all package logs through logx.Default to verify SEC-02: user
	// prompt and reply text never leak into logs.
	sink := &captureHandler{}
	prev := logx.Default()
	logx.SetDefault(logx.NewSlogLogger("test", logx.WithHandler(sink)))
	t.Cleanup(func() { logx.SetDefault(prev) })

	var mu sync.Mutex
	var events []core.FreefallEvent
	emit := func(ev core.FreefallEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}

	cfg := config.DefaultFreefall()
	cfg.Enabled = true
	cfg.Mode = "sandbox"

	var seenPrompt string
	mgr := newHelperManager(cfg, emit, "interactive", &seenPrompt)
	t.Cleanup(func() { _ = mgr.Stop(context.Background()) })

	ctx := context.Background()
	if err := mgr.Send(ctx, "私密密码123"); err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	if seenPrompt != "私密密码123" {
		t.Fatalf("prompt passed to command = %q, want 私密密码123", seenPrompt)
	}

	waitFor(t, 2*time.Second, func() bool {
		st := mgr.State()
		return st.Running && st.Ready && st.LastReply == "回复:私密密码123"
	})

	// Second Send reuses the live session via stdin.
	if err := mgr.Send(ctx, "打开窗口"); err != nil {
		t.Fatalf("second Send failed: %v", err)
	}
	waitFor(t, 2*time.Second, func() bool {
		return mgr.State().LastReply == "回复:打开窗口"
	})

	// Clear clears last reply.
	if err := mgr.Clear(ctx); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	if got := mgr.State().LastReply; got != "" {
		t.Fatalf("LastReply after Clear = %q, want empty", got)
	}

	// Overlay command forwards cleanly.
	if err := mgr.Overlay(ctx, false); err != nil {
		t.Fatalf("Overlay failed: %v", err)
	}
	waitFor(t, 2*time.Second, func() bool {
		return mgr.State().LastAction == "/overlay off"
	})

	// Stop sends /quit cleanly.
	if err := mgr.Stop(ctx); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	waitFor(t, 2*time.Second, func() bool {
		return !mgr.State().Running
	})

	// SEC-02: neither the prompt nor the reply text appeared in logs.
	logged := sink.String()
	if strings.Contains(logged, "私密密码123") || strings.Contains(logged, "打开窗口") {
		t.Fatalf("SEC-02 violation: user/reply text leaked into logs: %s", logged)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) == 0 {
		t.Fatal("expected emitted events")
	}
}

func TestSanitizeInstructionPreventsStdinSlashInjection(t *testing.T) {
	got := sanitizeInstruction("hello\n/quit\r\n/overlay off")
	if strings.ContainsAny(got, "\r\n") {
		t.Fatalf("sanitized instruction still contains newline: %q", got)
	}
	if got != "hello /quit /overlay off" {
		t.Fatalf("sanitized = %q", got)
	}
}

func TestToggleStartsAndStopsAtomically(t *testing.T) {
	cfg := config.DefaultFreefall()
	cfg.Enabled = true
	cfg.TimeoutSeconds = 0 // verify 0 (no timeout) is preserved
	var seenTimeout int = -1
	mgr := NewWithCommandBuilder(cfg, nil, func(c config.FreefallConfig, _ string) *exec.Cmd {
		seenTimeout = c.TimeoutSeconds
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperFreefallProcess$")
		cmd.Env = append(os.Environ(), "ICODE_TEST_FREEFALL_HELPER=interactive")
		return cmd
	})
	t.Cleanup(func() { _ = mgr.Stop(context.Background()) })

	ctx := context.Background()
	state1, err := mgr.Toggle(ctx)
	if err != nil || state1 != "started" {
		t.Fatalf("first Toggle = (%q, %v), want started", state1, err)
	}
	if seenTimeout != 0 {
		t.Fatalf("TimeoutSeconds = %d, want 0 preserved", seenTimeout)
	}
	waitFor(t, 2*time.Second, func() bool { return mgr.State().Ready })

	state2, err := mgr.Toggle(ctx)
	if err != nil || state2 != "stopped" {
		t.Fatalf("second Toggle = (%q, %v), want stopped", state2, err)
	}
	waitFor(t, 2*time.Second, func() bool { return !mgr.State().Running })
}

func TestManagerDisabledStopsActiveSession(t *testing.T) {
	cfg := config.DefaultFreefall()
	cfg.Enabled = true
	mgr := newHelperManager(cfg, nil, "interactive", nil)
	t.Cleanup(func() { _ = mgr.Stop(context.Background()) })

	ctx := context.Background()
	if err := mgr.Start(ctx, ""); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	waitFor(t, 2*time.Second, func() bool { return mgr.State().Ready })

	disabledCfg := cfg
	disabledCfg.Enabled = false
	if err := mgr.UpdateConfig(disabledCfg); err != nil {
		t.Fatalf("UpdateConfig disable failed: %v", err)
	}
	if st := mgr.State(); st.Enabled || st.Running {
		t.Fatalf("expected disabled and stopped, got %+v", st)
	}
	if err := mgr.Send(ctx, "test"); err != ErrDisabled {
		t.Fatalf("Send while disabled = %v, want ErrDisabled", err)
	}
}

func TestManagerCapturesStderrOnCrash(t *testing.T) {
	cfg := config.DefaultFreefall()
	cfg.Enabled = true
	mgr := newHelperManager(cfg, nil, "crash", nil)
	t.Cleanup(func() { _ = mgr.Stop(context.Background()) })

	ctx := context.Background()
	if err := mgr.Start(ctx, ""); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	waitFor(t, 2*time.Second, func() bool {
		st := mgr.State()
		return !st.Running && strings.Contains(st.LastError, "skydive auth token missing")
	})
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("timed out waiting for condition")
}
