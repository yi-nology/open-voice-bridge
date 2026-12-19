package freefall

import (
	"bufio"
	"context"
	"io"
	"os"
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
	maxStderrBytes     = 2048
	gracefulWait       = 800 * time.Millisecond
	interruptWait      = 1500 * time.Millisecond
	killWait           = 500 * time.Millisecond
	maxStdoutLineBytes = 256 * 1024
	maxStderrLineBytes = 32 * 1024
	stdinQueueCap      = 32
)

type activeProc struct {
	cmd  *exec.Cmd
	done chan struct{}
	gen  uint64
	ioWG sync.WaitGroup

	inCh        chan string
	stdinMu     sync.Mutex
	stdin       io.WriteCloser
	stdinClosed bool

	stderrMu  sync.Mutex
	stderrBuf []byte
}

func (p *activeProc) closeStdin() {
	p.stdinMu.Lock()
	if !p.stdinClosed && p.stdin != nil {
		p.stdinClosed = true
		_ = p.stdin.Close()
	}
	p.stdinMu.Unlock()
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
	remain := maxStderrBytes - len(p.stderrBuf)
	if len(trimmed)+1 > remain {
		if remain <= 1 {
			return
		}
		trimmed = trimmed[:remain-1]
	}
	p.stderrBuf = append(p.stderrBuf, []byte(trimmed+"\n")...)
}

func (p *activeProc) stderrSummary() string {
	p.stderrMu.Lock()
	defer p.stderrMu.Unlock()
	return strings.TrimSpace(string(p.stderrBuf))
}

// readBoundedLine reads one newline-delimited record without ever stalling the
// underlying pipe when a child emits an oversized line: bytes past maxBytes are
// discarded until the next '\n' while the reader keeps draining to EOF.
func readBoundedLine(br *bufio.Reader, maxBytes int) (string, bool) {
	var buf []byte
	overflow := false
	for {
		chunk, err := br.ReadSlice('\n')
		if !overflow {
			if len(buf)+len(chunk) > maxBytes {
				overflow = true
			} else {
				buf = append(buf, chunk...)
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if len(buf) > 0 || err == nil {
			return strings.TrimRight(string(buf), "\r\n"), true
		}
		return "", false
	}
}

// Manager owns the single optional `freefall --interactive` child process.
// State reads never block on process IO (R8), stdin writes run through a
// bounded non-blocking queue so a wedged child never deadlocks Stop(), and
// user/reply text is never written to logs (SEC-02).
type Manager struct {
	opMu sync.Mutex // serializes Start / Stop / Toggle / UpdateConfig transitions
	mu   sync.Mutex // fast in-memory state only; never held across IO

	cfg        config.FreefallConfig
	emit       func(core.FreefallEvent)
	cmdBuilder func(cfg config.FreefallConfig, prompt string) *exec.Cmd

	proc       *activeProc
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
		Enabled:   m.cfg.Enabled,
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

// UpdateConfig applies a new configuration under opMu so disabling cannot race
// with an in-flight Start() and leak an orphan child process.
func (m *Manager) UpdateConfig(cfg config.FreefallConfig) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.mu.Lock()
	m.cfg = cfg
	running := m.running
	m.mu.Unlock()

	if !cfg.Enabled && running {
		m.stopLocked(context.Background())
	}
	return nil
}

// Send forwards one sanitized single-line text instruction to Freefall. If no
// session is running, it starts one with --prompt=<text>; otherwise it queues
// one line to stdin without blocking.
func (m *Manager) Send(ctx context.Context, text string) error {
	sanitized := sanitizeInstruction(text)
	if sanitized == "" {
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
		if err := m.Start(ctx, sanitized); err != nil {
			return err
		}
		m.publish(core.FreefallEvent{
			Kind:    "sent",
			Text:    sanitized,
			Running: true,
			At:      nowRFC3339(),
		})
		return nil
	}
	if err := m.writeLine(sanitized); err != nil {
		return err
	}
	log.Info("freefall instruction sent", "chars", len([]rune(sanitized)))
	m.publish(core.FreefallEvent{
		Kind:    "sent",
		Text:    sanitized,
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
	return m.startLocked(ctx, prompt)
}

// Toggle atomically stops a running Freefall session or starts a fresh one.
func (m *Manager) Toggle(ctx context.Context) (string, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.mu.Lock()
	enabled := m.cfg.Enabled
	running := m.running
	m.mu.Unlock()
	if !enabled {
		return "", ErrDisabled
	}
	if running {
		m.stopLocked(ctx)
		return "stopped", nil
	}
	if err := m.startLocked(ctx, ""); err != nil {
		return "", err
	}
	return "started", nil
}

func (m *Manager) startLocked(_ context.Context, prompt string) error {
	m.mu.Lock()
	cfg := m.cfg
	running := m.running
	m.mu.Unlock()

	if !cfg.Enabled {
		return ErrDisabled
	}
	if running {
		if sanitized := sanitizeInstruction(prompt); sanitized != "" {
			if err := m.writeLine(sanitized); err != nil {
				return err
			}
			m.publish(core.FreefallEvent{
				Kind:    "sent",
				Text:    sanitized,
				Running: true,
				Ready:   m.isReady(),
				At:      nowRFC3339(),
			})
		}
		return nil
	}

	cmd := m.cmdBuilder(cfg, sanitizeInstruction(prompt))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		m.recordError("create stdin pipe: " + err.Error())
		return oeerrors.Wrap(err, "freefall stdin pipe")
	}
	// Explicit OS pipes keep cmd.Wait() from racing with our stdout/stderr
	// readers, so trailing [SKYDIVE TEXT] and error lines are never dropped.
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		m.recordError("create stdout pipe: " + err.Error())
		return oeerrors.Wrap(err, "freefall stdout pipe")
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		m.recordError("create stderr pipe: " + err.Error())
		return oeerrors.Wrap(err, "freefall stderr pipe")
	}
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		_ = stderrR.Close()
		_ = stderrW.Close()
		msg := "启动 freefall 失败：" + err.Error()
		m.recordError(msg)
		return oeerrors.Wrap(err, "start freefall")
	}
	// Parent closes its write ends immediately so readers see EOF on child exit.
	_ = stdoutW.Close()
	_ = stderrW.Close()

	m.mu.Lock()
	m.gen++
	gen := m.gen
	proc := &activeProc{
		cmd:   cmd,
		stdin: stdin,
		done:  make(chan struct{}),
		gen:   gen,
		inCh:  make(chan string, stdinQueueCap),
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

	proc.ioWG.Add(2)
	async.GoSafe(func() {
		defer proc.ioWG.Done()
		defer func() { _ = stdoutR.Close() }()
		m.readStdout(proc, stdoutR)
	})
	async.GoSafe(func() {
		defer proc.ioWG.Done()
		defer func() { _ = stderrR.Close() }()
		m.readStderr(proc, stderrR)
	})
	async.GoSafe(func() { m.stdinLoop(proc) })
	async.GoSafe(func() { m.waitProcess(proc) })
	return nil
}

func (m *Manager) stdinLoop(proc *activeProc) {
	defer proc.closeStdin()
	for line := range proc.inCh {
		proc.stdinMu.Lock()
		closed := proc.stdinClosed
		w := proc.stdin
		proc.stdinMu.Unlock()
		if closed || w == nil {
			return
		}
		if _, err := io.WriteString(w, line+"\n"); err != nil {
			return
		}
	}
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
	m.lastAction = ""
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
// and clears overlay) -> Kill. Never blocks indefinitely on a wedged stdin pipe.
func (m *Manager) Stop(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.stopLocked(ctx)
	return nil
}

func (m *Manager) stopLocked(ctx context.Context) {
	m.mu.Lock()
	proc := m.proc
	running := m.running
	m.mu.Unlock()
	if !running || proc == nil {
		return
	}

	// Stage 1: ask freefall --interactive to quit cleanly via stdin /quit + EOF.
	select {
	case proc.inCh <- "/quit":
	default:
	}
	proc.closeStdin()

	if waitDone(proc.done, gracefulWait, ctx) {
		return
	}

	// Stage 2: send SIGINT with its own shutdown budget so freefall can release
	// held desktop inputs and clear the overlay even if caller ctx is near deadline.
	if proc.cmd.Process != nil {
		_ = proc.cmd.Process.Signal(interruptSignal)
	}
	if waitDone(proc.done, interruptWait, nil) {
		return
	}

	// Stage 3: hard kill fallback so no child process is leaked.
	if proc.cmd.Process != nil {
		_ = proc.cmd.Process.Kill()
	}
	waitDone(proc.done, killWait, nil)
}

func waitDone(done <-chan struct{}, timeout time.Duration, ctx context.Context) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	if ctx == nil {
		select {
		case <-done:
			return true
		case <-timer.C:
			return false
		}
	}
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
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-proc.done:
		return ErrNotRunning
	case proc.inCh <- line:
		return nil
	case <-timer.C:
		return oeerrors.New("freefall stdin queue busy")
	}
}

func (m *Manager) readStdout(proc *activeProc, r io.Reader) {
	br := bufio.NewReaderSize(r, 8192)
	for {
		line, ok := readBoundedLine(br, maxStdoutLineBytes)
		if !ok {
			return
		}
		ev, matched := ParseLine(line)
		if !matched {
			continue
		}
		m.handleLineEvent(proc.gen, ev)
	}
}

func (m *Manager) readStderr(proc *activeProc, r io.Reader) {
	br := bufio.NewReaderSize(r, 4096)
	for {
		line, ok := readBoundedLine(br, maxStderrLineBytes)
		if !ok {
			return
		}
		proc.appendStderr(line)
	}
}

func (m *Manager) waitProcess(proc *activeProc) {
	// Drain stdout and stderr pipes completely before cmd.Wait() closes anything.
	proc.ioWG.Wait()
	err := proc.cmd.Wait()
	proc.closeStdin()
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
		m.lastErr = ""
	case "reply":
		m.lastReply = ev.Text
	case "clear":
		m.lastReply = ""
		m.lastAction = ""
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
