package freefall

import (
	"bufio"
	"context"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/oekit/concurrency/async"
	"github.com/oekit/logx"
	oeerrors "github.com/oekit/pkg/errors"

	"github.com/yi-nology/open-voice-bridge/internal/config"
	"github.com/yi-nology/open-voice-bridge/internal/core"
)

var log = logx.Delegating("freefall")

var (
	ErrDisabled   = oeerrors.New("freefall is disabled")
	ErrNotRunning = oeerrors.New("freefall session is not running")
	ErrEmptyText  = oeerrors.New("instruction text is required")
)

const (
	maxStderrBytes  = 2048
	gracefulWait    = 800 * time.Millisecond
	interruptWait   = 1500 * time.Millisecond
	killWait        = 500 * time.Millisecond
	scanBufferLimit = 256 * 1024
)

type activeProc struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	done  chan struct{}
	gen   uint64

	stderrMu  sync.Mutex
	stderrBuf []byte
}

func (p *activeProc) appendStderr(line string) {
	p.stderrMu.Lock()
	defer p.stderrMu.Unlock()
	if len(p.stderrBuf) >= maxStderrBytes {
		return
	}
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return
	}
	if len(p.stderrBuf)+len(trimmed)+1 > maxStderrBytes {
		trimmed = trimmed[:maxStderrBytes-len(p.stderrBuf)]
	}
	p.stderrBuf = append(p.stderrBuf, []byte(trimmed+"\n")...)
}

func (p *activeProc) stderrSummary() string {
	p.stderrMu.Lock()
	defer p.stderrMu.Unlock()
	return strings.TrimSpace(string(p.stderrBuf))
}

// Manager owns the single optional `freefall --interactive` child process.
// State reads never block on process IO (R8), and user/reply text is never
// written to logs (SEC-02).
type Manager struct {
	opMu sync.Mutex // serializes Start / Stop / UpdateConfig lifecycle transitions
	mu   sync.Mutex // fast in-memory state only; never held across IO

	cfg        config.FreefallConfig
	emit       func(core.FreefallEvent)
	cmdBuilder func(cfg config.FreefallConfig, prompt string) *exec.Cmd

	proc       *activeProc
	stdinMu    sync.Mutex
	gen        uint64
	running    bool
	ready      bool
	connecting bool
	startedAt  time.Time
	lastReply  string
	lastAction string
	lastErr    string
}

// New constructs a Manager with the production exec.Command runner.
func New(cfg config.FreefallConfig, emit func(core.FreefallEvent)) *Manager {
	m := &Manager{
		cfg:  cfg,
		emit: emit,
	}
	m.cmdBuilder = defaultCommand
	return m
}

// NewWithCommandBuilder constructs a Manager with a custom command builder for
// tests (e.g. running a stub binary or helper subprocess over real pipes).
func NewWithCommandBuilder(cfg config.FreefallConfig, emit func(core.FreefallEvent), builder func(config.FreefallConfig, string) *exec.Cmd) *Manager {
	m := New(cfg, emit)
	if builder != nil {
		m.cmdBuilder = builder
	}
	return m
}

func defaultCommand(cfg config.FreefallConfig, prompt string) *exec.Cmd {
	binary := strings.TrimSpace(cfg.Binary)
	if binary == "" {
		binary = config.DefaultFreefallBinary
	}
	return exec.Command(ExpandHome(binary), BuildArgs(cfg, prompt)...)
}

// State returns the full typed wire view for the admin UI.
func (m *Manager) State() core.FreefallStateView {
	m.mu.Lock()
	defer m.mu.Unlock()
	started := ""
	if !m.startedAt.IsZero() {
		started = m.startedAt.Format(time.RFC3339)
	}
	return core.FreefallStateView{
		Enabled:        m.cfg.Enabled,
		Running:        m.running,
		Ready:          m.ready,
		Connecting:     m.connecting,
		Binary:         m.cfg.Binary,
		Mode:           m.cfg.Mode,
		Context:        m.cfg.Context,
		TimeoutSeconds: m.cfg.TimeoutSeconds,
		PlayAudio:      m.cfg.PlayAudio,
		Overlay:        m.cfg.OverlayEnabled(),
		CommandPrefix:  m.cfg.CommandPrefix,
		LastReply:      m.lastReply,
		LastAction:     m.lastAction,
		LastError:      m.lastErr,
		StartedAt:      started,
	}
}

// Snapshot returns the compact live state for SSE initial snapshots (I4).
func (m *Manager) Snapshot() core.FreefallSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return core.FreefallSnapshot{
		Running:   m.running,
		Ready:     m.ready,
		LastReply: m.lastReply,
	}
}

// Enabled reports whether the Freefall bridge is currently enabled.
func (m *Manager) Enabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.Enabled
}

// CommandPrefix returns the configured voice prefix ("" if disabled).
func (m *Manager) CommandPrefix() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.CommandPrefix
}

// Check inspects the local host using the live configuration.
func (m *Manager) Check() core.FreefallCheckView {
	m.mu.Lock()
	cfg := m.cfg
	m.mu.Unlock()
	return Check(cfg)
}

// UpdateConfig applies a new configuration. Disabling stops any running
// session so no orphan child process survives a toggle-off.
func (m *Manager) UpdateConfig(cfg config.FreefallConfig) error {
	m.mu.Lock()
	m.cfg = cfg
	running := m.running
	m.mu.Unlock()

	if !cfg.Enabled && running {
		return m.Stop(context.Background())
	}
	return nil
}

// Send forwards one text instruction to Freefall. If no session is running,
// it starts one with --prompt=<text>; otherwise it writes one line to stdin.
func (m *Manager) Send(ctx context.Context, text string) error {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ErrEmptyText
	}
	m.mu.Lock()
	enabled := m.cfg.Enabled
	running := m.running
	m.mu.Unlock()
	if !enabled {
		return ErrDisabled
	}
	if !running {
		if err := m.Start(ctx, trimmed); err != nil {
			return err
		}
		m.publish(core.FreefallEvent{
			Kind:    "sent",
			Text:    trimmed,
			Running: true,
			At:      nowRFC3339(),
		})
		return nil
	}
	if err := m.writeLine(trimmed); err != nil {
		return err
	}
	log.Info("freefall instruction sent", "chars", len([]rune(trimmed)))
	m.publish(core.FreefallEvent{
		Kind:    "sent",
		Text:    trimmed,
		Running: true,
		Ready:   m.isReady(),
		At:      nowRFC3339(),
	})
	return nil
}

// Start launches `freefall --interactive`. When prompt is non-empty and a
// session is already running, it forwards the prompt instead of starting a
// second process.
func (m *Manager) Start(ctx context.Context, prompt string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.mu.Lock()
	cfg := m.cfg
	running := m.running
	m.mu.Unlock()

	if !cfg.Enabled {
		return ErrDisabled
	}
	if running {
		if trimmed := strings.TrimSpace(prompt); trimmed != "" {
			if err := m.writeLine(trimmed); err != nil {
				return err
			}
			m.publish(core.FreefallEvent{
				Kind:    "sent",
				Text:    trimmed,
				Running: true,
				Ready:   m.isReady(),
				At:      nowRFC3339(),
			})
		}
		return nil
	}

	cmd := m.cmdBuilder(cfg, prompt)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		m.recordError("create stdin pipe: " + err.Error())
		return oeerrors.Wrap(err, "freefall stdin pipe")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		m.recordError("create stdout pipe: " + err.Error())
		return oeerrors.Wrap(err, "freefall stdout pipe")
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		m.recordError("create stderr pipe: " + err.Error())
		return oeerrors.Wrap(err, "freefall stderr pipe")
	}

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		msg := "启动 freefall 失败：" + err.Error()
		m.recordError(msg)
		return oeerrors.Wrap(err, "start freefall")
	}

	m.mu.Lock()
	m.gen++
	gen := m.gen
	proc := &activeProc{
		cmd:   cmd,
		stdin: stdin,
		done:  make(chan struct{}),
		gen:   gen,
	}
	m.proc = proc
	m.running = true
	m.ready = false
	m.connecting = true
	m.startedAt = time.Now()
	m.lastErr = ""
	m.lastReply = ""
	m.lastAction = ""
	m.mu.Unlock()

	log.Info("freefall session started", "mode", cfg.Mode, "pid", cmd.Process.Pid)
	m.publish(core.FreefallEvent{
		Kind:    "state",
		Text:    "连接中…",
		Running: true,
		Ready:   false,
		At:      nowRFC3339(),
	})

	async.GoSafe(func() { m.readStdout(proc, stdout) })
	async.GoSafe(func() { m.readStderr(proc, stderr) })
	async.GoSafe(func() { m.waitProcess(proc) })
	_ = ctx
	return nil
}

// Clear erases Freefall's desktop ink overlay via `/clear`.
func (m *Manager) Clear(_ context.Context) error {
	if !m.isRunning() {
		return ErrNotRunning
	}
	if err := m.writeLine("/clear"); err != nil {
		return err
	}
	m.mu.Lock()
	m.lastReply = ""
	m.mu.Unlock()
	m.publish(core.FreefallEvent{
		Kind:    "clear",
		Running: true,
		Ready:   m.isReady(),
		At:      nowRFC3339(),
	})
	return nil
}

// Overlay toggles Freefall's click-through ink layer via `/overlay on|off`.
func (m *Manager) Overlay(_ context.Context, visible bool) error {
	if !m.isRunning() {
		return ErrNotRunning
	}
	cmd := "/overlay off"
	if visible {
		cmd = "/overlay on"
	}
	return m.writeLine(cmd)
}

// Stop gracefully terminates the active Freefall child process using a
// 3-stage ladder: `/quit` on stdin -> SIGINT (so freefall releases held keys
// and clears overlay) -> Kill.
func (m *Manager) Stop(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.mu.Lock()
	proc := m.proc
	running := m.running
	m.mu.Unlock()
	if !running || proc == nil {
		return nil
	}

	// Stage 1: ask freefall --interactive to quit cleanly via stdin EOF.
	_ = m.writeLineTo(proc, "/quit")
	m.stdinMu.Lock()
	if proc.stdin != nil {
		_ = proc.stdin.Close()
	}
	m.stdinMu.Unlock()

	if waitDone(ctx, proc.done, gracefulWait) {
		return nil
	}

	// Stage 2: send SIGINT so freefall's interrupt handler resets overlay/inputs.
	if proc.cmd.Process != nil {
		_ = proc.cmd.Process.Signal(interruptSignal)
	}
	if waitDone(ctx, proc.done, interruptWait) {
		return nil
	}

	// Stage 3: hard kill fallback so no child process is leaked.
	if proc.cmd.Process != nil {
		_ = proc.cmd.Process.Kill()
	}
	waitDone(ctx, proc.done, killWait)
	return nil
}

func waitDone(ctx context.Context, done <-chan struct{}, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	case <-timer.C:
		return false
	}
}

func (m *Manager) writeLine(line string) error {
	m.mu.Lock()
	proc := m.proc
	running := m.running
	m.mu.Unlock()
	if !running || proc == nil {
		return ErrNotRunning
	}
	return m.writeLineTo(proc, line)
}

func (m *Manager) writeLineTo(proc *activeProc, line string) error {
	m.stdinMu.Lock()
	defer m.stdinMu.Unlock()
	if proc.stdin == nil {
		return ErrNotRunning
	}
	_, err := io.WriteString(proc.stdin, line+"\n")
	if err != nil {
		return oeerrors.Wrap(err, "write freefall stdin")
	}
	return nil
}

func (m *Manager) readStdout(proc *activeProc, r io.Reader) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 8192), scanBufferLimit)
	for scanner.Scan() {
		ev, ok := ParseLine(scanner.Text())
		if !ok {
			continue
		}
		m.handleLineEvent(proc.gen, ev)
	}
}

func (m *Manager) readStderr(proc *activeProc, r io.Reader) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 4096), 32768)
	for scanner.Scan() {
		proc.appendStderr(scanner.Text())
	}
}

func (m *Manager) waitProcess(proc *activeProc) {
	err := proc.cmd.Wait()
	close(proc.done)

	m.mu.Lock()
	if m.gen != proc.gen {
		m.mu.Unlock()
		return
	}
	m.running = false
	m.ready = false
	m.connecting = false
	m.proc = nil
	m.mu.Unlock()

	stderrText := proc.stderrSummary()
	if err != nil {
		detail := stderrText
		if detail == "" {
			detail = err.Error()
		}
		m.mu.Lock()
		if m.gen == proc.gen {
			m.lastErr = detail
		}
		m.mu.Unlock()
		log.Warn("freefall exited with error", "err", err)
		m.publish(core.FreefallEvent{
			Kind:    "error",
			Text:    "会话已退出",
			Detail:  detail,
			Running: false,
			Ready:   false,
			At:      nowRFC3339(),
		})
		return
	}

	log.Info("freefall session closed")
	m.publish(core.FreefallEvent{
		Kind:    "done",
		Text:    "会话已结束",
		Detail:  stderrText,
		Running: false,
		Ready:   false,
		At:      nowRFC3339(),
	})
}

func (m *Manager) handleLineEvent(gen uint64, ev LineEvent) {
	m.mu.Lock()
	if m.gen != gen {
		m.mu.Unlock()
		return
	}
	switch ev.Kind {
	case "state":
		m.ready = true
		m.connecting = false
	case "reply":
		m.lastReply = ev.Text
	case "clear":
		m.lastReply = ""
	case "action":
		m.lastAction = ev.Text
	}
	running := m.running
	ready := m.ready
	m.mu.Unlock()

	// SEC-02: never log user prompt or Skydive reply text; length only.
	log.Info("freefall event", "kind", ev.Kind, "chars", len([]rune(ev.Text)))
	m.publish(core.FreefallEvent{
		Kind:    ev.Kind,
		Text:    ev.Text,
		Detail:  ev.Detail,
		Running: running,
		Ready:   ready,
		At:      nowRFC3339(),
	})
}

func (m *Manager) recordError(msg string) {
	m.mu.Lock()
	m.lastErr = msg
	running := m.running
	ready := m.ready
	m.mu.Unlock()
	log.Warn("freefall error", "err", msg)
	m.publish(core.FreefallEvent{
		Kind:    "error",
		Text:    msg,
		Running: running,
		Ready:   ready,
		At:      nowRFC3339(),
	})
}

func (m *Manager) publish(ev core.FreefallEvent) {
	if m.emit != nil {
		m.emit(ev)
	}
}

func (m *Manager) isRunning() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running
}

func (m *Manager) isReady() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ready
}

func nowRFC3339() string {
	return time.Now().Format(time.RFC3339)
}
