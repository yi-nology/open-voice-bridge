//go:build windows

package remap

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/oekit/concurrency/async"
	"github.com/oekit/logx"
	oeerrors "github.com/oekit/pkg/errors"

	"github.com/yi-nology/open-voice-bridge/internal/core"
	"github.com/yi-nology/open-voice-bridge/internal/fsutil"
	"github.com/yi-nology/open-voice-bridge/internal/keys"
	"github.com/yi-nology/open-voice-bridge/internal/paste"
)

var (
	log = logx.Delegating("remap")

	winUser32               = syscall.NewLazyDLL("user32.dll")
	winKernel32             = syscall.NewLazyDLL("kernel32.dll")
	procSetWinHook          = winUser32.NewProc("SetWindowsHookExW")
	procUnhookWinHook       = winUser32.NewProc("UnhookWindowsHookEx")
	procCallNextWinHook     = winUser32.NewProc("CallNextHookEx")
	procGetWinMessage       = winUser32.NewProc("GetMessageW")
	procPeekWinMessage      = winUser32.NewProc("PeekMessageW")
	procPostWinThreadMsg    = winUser32.NewProc("PostThreadMessageW")
	procGetWinCurrentThread = winKernel32.NewProc("GetCurrentThreadId")
)

const (
	winWhKeyboardLL = 13
	winWmKeyDown    = 0x0100
	winWmKeyUp      = 0x0101
	winWmSysKeyDown = 0x0104
	winWmSysKeyUp   = 0x0105
	winWmQuit       = 0x0012
	winPmNoRemove   = 0x0000
)

type winKbdHook struct {
	VkCode      uint32
	ScanCode    uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type winMsg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

type Config struct {
	MappingPath string
	SocketPath  string
	SocketGroup int
	AgentUID    int
}

type Daemon struct {
	cfg Config

	mu        sync.RWMutex
	mapping   map[string]string
	rewritten map[string]string
	actions   map[int]AgentAction
	capturing bool
	keyTotal  int64
	keyCounts map[string]int64
	pressed   map[uint32]bool

	gestureMu sync.Mutex
	gestures  *GestureEngine

	stateMu sync.Mutex
	tid     uint32
	hook    uintptr
	cancel  context.CancelFunc
	ready   chan struct{}
	done    chan struct{}
}

var (
	winDaemonMu     sync.Mutex
	activeWinDaemon *Daemon
	winHookCallback uintptr
)

func New(cfg Config) *Daemon {
	if cfg.MappingPath == "" {
		cfg.MappingPath = DefaultWindowsMappingPath()
	}
	return &Daemon{
		cfg:       cfg,
		mapping:   MergeDefaults(nil),
		keyCounts: map[string]int64{},
		pressed:   map[uint32]bool{},
		ready:     make(chan struct{}),
		done:      make(chan struct{}),
	}
}

// DefaultWindowsMappingPath returns %APPDATA%\xiaoyao\mapping.json.
func DefaultWindowsMappingPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = "."
	}
	return filepath.Join(dir, "xiaoyao", "mapping.json")
}

// DefaultWindowsStatusPath returns %APPDATA%\xiaoyao\windows-helper-status.json.
func DefaultWindowsStatusPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = "."
	}
	return filepath.Join(dir, "xiaoyao", "windows-helper-status.json")
}

func (d *Daemon) Run(ctx context.Context) error {
	mapping, err := Load(d.cfg.MappingPath)
	if err != nil {
		return oeerrors.Wrap(err, "load mapping")
	}
	d.setMapping(mapping)
	d.publishStatus()

	if winHookCallback == 0 {
		winHookCallback = syscall.NewCallback(winRemapHookProc)
	}
	runCtx, cancel := context.WithCancel(ctx)
	d.stateMu.Lock()
	d.cancel = cancel
	d.stateMu.Unlock()

	readyOnce := sync.Once{}
	signalReady := func() { readyOnce.Do(func() { close(d.ready) }) }

	async.GoSafe(func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(d.done)

		var initMsg winMsg
		procPeekWinMessage.Call(uintptr(unsafe.Pointer(&initMsg)), 0, 0, 0, winPmNoRemove)

		tid, _, _ := procGetWinCurrentThread.Call()
		h, _, hookErr := procSetWinHook.Call(winWhKeyboardLL, winHookCallback, 0, 0)
		d.stateMu.Lock()
		d.tid = uint32(tid)
		d.hook = h
		d.stateMu.Unlock()

		winDaemonMu.Lock()
		activeWinDaemon = d
		winDaemonMu.Unlock()
		signalReady()

		if h == 0 {
			log.Warn("Windows keyboard hook unavailable", "err", hookErr)
			return
		}
		defer procUnhookWinHook.Call(h)

		var msg winMsg
		for {
			r, _, _ := procGetWinMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if r == 0 || int32(r) == -1 {
				return
			}
		}
	})

	<-runCtx.Done()
	<-d.ready
	d.stateMu.Lock()
	tid := d.tid
	d.stateMu.Unlock()
	if tid != 0 {
		procPostWinThreadMsg.Call(uintptr(tid), winWmQuit, 0, 0)
	}
	<-d.done
	return nil
}

func (d *Daemon) Close(ctx context.Context) error {
	d.resetGestures()
	d.stateMu.Lock()
	cancel := d.cancel
	d.stateMu.Unlock()
	if cancel != nil {
		cancel()
	}
	winDaemonMu.Lock()
	if activeWinDaemon == d {
		activeWinDaemon = nil
	}
	winDaemonMu.Unlock()
	select {
	case <-d.ready:
		d.stateMu.Lock()
		tid := d.tid
		d.stateMu.Unlock()
		if tid != 0 {
			procPostWinThreadMsg.Call(uintptr(tid), winWmQuit, 0, 0)
		}
	case <-ctx.Done():
		return nil
	}
	select {
	case <-d.done:
	case <-ctx.Done():
	}
	return nil
}

func RemotePresent() bool        { return true }
func RemoteEventPaths() []string { return nil }

func (d *Daemon) resetGestures() {
	d.gestureMu.Lock()
	eng := d.gestures
	d.gestureMu.Unlock()
	if eng != nil {
		eng.Reset()
	}
}

func (d *Daemon) setMapping(mapping map[string]string) {
	d.resetGestures()
	merged := MergeDefaults(mapping)
	rewritten, actions := RewriteAgentActions(merged)
	d.mu.Lock()
	d.mapping = merged
	d.rewritten = rewritten
	d.actions = actions
	d.mu.Unlock()
}

func (d *Daemon) publishStatus() {
	d.mu.RLock()
	resp := core.HelperResponse{
		OK:            true,
		KeydActive:    true,
		RemotePresent: true,
		Config:        d.cfg.MappingPath,
		Mapping:       d.mapping,
		KeyTotal:      d.keyTotal,
		KeyCounts:     d.keyCounts,
	}
	d.mu.RUnlock()
	data, err := json.MarshalIndent(resp, "", "  ")
	if err != nil {
		return
	}
	statusPath := DefaultWindowsStatusPath()
	_ = os.MkdirAll(filepath.Dir(statusPath), 0o700)
	_ = fsutil.WriteAtomic(statusPath, append(data, '\n'), 0o600)
}

func (d *Daemon) onKeyEvent(vk uint32, down bool) {
	name, ok := vkToSourceName(vk)
	if !ok {
		return
	}
	d.mu.Lock()
	if !down {
		delete(d.pressed, vk)
	}
	if down && d.pressed[vk] {
		// Suppress OS autorepeat so GestureEngine sees clean single-press edges.
		d.mu.Unlock()
		return
	}
	if down {
		d.pressed[vk] = true
		d.keyTotal++
		d.keyCounts[name]++
	}
	capturing := d.capturing
	action := d.rewritten[name]
	actions := d.actions
	d.mu.Unlock()

	if capturing {
		return
	}
	if action == "" || action == "native" {
		return
	}
	value := 0
	if down {
		value = 1
	}
	binding, err := ParseGestureBinding(action)
	if err == nil && binding.HasMultiGesture() {
		d.getGestures().Handle(name, binding, value)
		return
	}
	if down {
		async.GoSafe(func() { d.runWindowsAction(action, actions) })
	}
}

func (d *Daemon) getGestures() *GestureEngine {
	d.gestureMu.Lock()
	defer d.gestureMu.Unlock()
	if d.gestures == nil {
		d.gestures = NewGestureEngine(DefaultDoubleTapWindow, DefaultLongPressDelay, func(inner string) {
			d.mu.RLock()
			actions := d.actions
			d.mu.RUnlock()
			async.GoSafe(func() { d.runWindowsAction(inner, actions) })
		})
	}
	return d.gestures
}

func (d *Daemon) runWindowsAction(action string, actions map[int]AgentAction) {
	if strings.HasPrefix(action, "seq(") {
		steps, err := ParseSeq(action)
		if err != nil {
			return
		}
		for _, step := range steps {
			if step.Delay > 0 {
				time.Sleep(step.Delay)
				continue
			}
			for _, code := range step.Codes {
				if slot, ok := keys.AgentSlotForCode(code); ok {
					if act, found := actions[slot]; found {
						d.runAgentStep(act)
					}
					continue
				}
				_ = paste.Key(context.Background(), keyLabelForCode(code))
			}
		}
		return
	}
	switch action {
	case "phrase-picker":
		d.runAgentStep(AgentAction{Kind: "phrase-picker"})
	case "noop", "":
		return
	default:
		if code, ok := ActionKeyCode(action); ok {
			_ = paste.Key(context.Background(), keyLabelForCode(code))
			return
		}
		if codes, ok := MacroTokenCodes(action); ok {
			parts := make([]string, 0, len(codes))
			for _, c := range codes {
				parts = append(parts, keyLabelForCode(c))
			}
			_ = paste.Key(context.Background(), strings.Join(parts, "+"))
		}
	}
}

func (d *Daemon) runAgentStep(act AgentAction) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	switch act.Kind {
	case "type":
		_ = paste.Text(ctx, act.Arg)
	case "open":
		_ = exec.CommandContext(ctx, "cmd", "/c", "start", "", act.Arg).Run()
	}
}

func vkToSourceName(vk uint32) (string, bool) {
	switch vk {
	case 0x74: // VK_F5 (default Xiaomi RC001/RC003 voice key on Windows HID)
		return "f5", true
	case 0x1B:
		return "esc", true
	}
	return "", false
}

func winRemapHookProc(nCode, wParam, lParam uintptr) uintptr {
	if int32(nCode) >= 0 && lParam != 0 {
		down := wParam == winWmKeyDown || wParam == winWmSysKeyDown
		up := wParam == winWmKeyUp || wParam == winWmSysKeyUp
		if down || up {
			kb := (*winKbdHook)(unsafe.Add(unsafe.Pointer(nil), int(lParam)))
			winDaemonMu.Lock()
			d := activeWinDaemon
			winDaemonMu.Unlock()
			if d != nil {
				d.onKeyEvent(kb.VkCode, down)
			}
		}
	}
	r, _, _ := procCallNextWinHook.Call(0, nCode, wParam, lParam)
	return r
}
