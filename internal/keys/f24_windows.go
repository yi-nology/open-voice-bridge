//go:build windows

package keys

import (
	"context"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/oekit/concurrency/async"
	"github.com/oekit/logx"
)

var (
	log = logx.Delegating("keys")

	keyUser32               = syscall.NewLazyDLL("user32.dll")
	procSetWindowsHookExW   = keyUser32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = keyUser32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = keyUser32.NewProc("CallNextHookEx")
	procGetMessageW         = keyUser32.NewProc("GetMessageW")
	procPeekMessageW        = keyUser32.NewProc("PeekMessageW")
	procPostThreadMessageW  = keyUser32.NewProc("PostThreadMessageW")
	procGetCurrentThreadId  = syscall.NewLazyDLL("kernel32.dll").NewProc("GetCurrentThreadId")
)

const (
	whKeyboardLL = 13
	wmKeyDown    = 0x0100
	wmKeyUp      = 0x0101
	wmSysKeyDown = 0x0104
	wmSysKeyUp   = 0x0105
	wmQuit       = 0x0012
	pmNoRemove   = 0x0000
	vkF5         = 0x74
	vkF24        = 0x87
	vkF25        = 0x88
)

type kbdLLHookStruct struct {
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

var (
	activeHookMu sync.Mutex
	activeHook   *winF24Watcher
	winHookCB    uintptr
)

type winF24Watcher struct {
	ch       chan struct{}
	phrases  chan int
	picker   chan struct{}
	actions  chan int
	mu       sync.Mutex
	tid      uint32
	hook     uintptr
	ready    chan struct{}
	done     chan struct{}
	pressed  map[uint32]bool
	cancelMu sync.Mutex
	cancel   context.CancelFunc
	closed   bool
}

func newF24Watcher() F24Watcher {
	return &winF24Watcher{
		ch:      make(chan struct{}, 8),
		phrases: make(chan int, 8),
		picker:  make(chan struct{}, 1),
		actions: make(chan int, 4),
		ready:   make(chan struct{}),
		done:    make(chan struct{}),
		pressed: map[uint32]bool{},
	}
}

func (w *winF24Watcher) C() <-chan struct{}      { return w.ch }
func (w *winF24Watcher) Phrases() <-chan int     { return w.phrases }
func (w *winF24Watcher) Picker() <-chan struct{} { return w.picker }
func (w *winF24Watcher) Actions() <-chan int     { return w.actions }

func (w *winF24Watcher) Start(ctx context.Context) error {
	if winHookCB == 0 {
		winHookCB = syscall.NewCallback(winKeyboardProc)
	}
	runCtx, cancel := context.WithCancel(ctx)
	w.cancelMu.Lock()
	w.cancel = cancel
	w.cancelMu.Unlock()

	readyOnce := sync.Once{}
	signalReady := func() { readyOnce.Do(func() { close(w.ready) }) }

	async.GoSafe(func() {
		// WH_KEYBOARD_LL installs a thread-local hook and requires message-loop
		// pumping on the exact OS thread that called SetWindowsHookExW.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(w.done)

		// Force creation of the Win32 message queue before advertising tid so
		// PostThreadMessageW(WM_QUIT) never fails with ERROR_INVALID_THREAD_ID.
		var initMsg winMsg
		procPeekMessageW.Call(uintptr(unsafe.Pointer(&initMsg)), 0, 0, 0, pmNoRemove)

		tid, _, _ := procGetCurrentThreadId.Call()
		h, _, err := procSetWindowsHookExW.Call(whKeyboardLL, winHookCB, 0, 0)
		w.mu.Lock()
		w.tid = uint32(tid)
		w.hook = h
		w.mu.Unlock()

		activeHookMu.Lock()
		if !w.isClosed() {
			activeHook = w
		}
		activeHookMu.Unlock()
		signalReady()

		if h == 0 {
			log.Warn("windows WH_KEYBOARD_LL hook unavailable", "err", err)
			return
		}
		defer procUnhookWindowsHookEx.Call(h)

		var msg winMsg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if r == 0 || int32(r) == -1 {
				return
			}
		}
	})

	async.GoSafe(func() {
		select {
		case <-runCtx.Done():
		case <-w.done:
		}
		<-w.ready
		w.mu.Lock()
		tid := w.tid
		w.mu.Unlock()
		if tid != 0 {
			procPostThreadMessageW.Call(uintptr(tid), wmQuit, 0, 0)
		}
	})
	return nil
}

func (w *winF24Watcher) isClosed() bool {
	w.cancelMu.Lock()
	defer w.cancelMu.Unlock()
	return w.closed
}

func (w *winF24Watcher) Close(ctx context.Context) error {
	w.cancelMu.Lock()
	w.closed = true
	cancel := w.cancel
	w.cancelMu.Unlock()
	if cancel != nil {
		cancel()
	}
	activeHookMu.Lock()
	if activeHook == w {
		activeHook = nil
	}
	activeHookMu.Unlock()
	select {
	case <-w.ready:
		w.mu.Lock()
		tid := w.tid
		w.mu.Unlock()
		if tid != 0 {
			procPostThreadMessageW.Call(uintptr(tid), wmQuit, 0, 0)
		}
	case <-ctx.Done():
		return nil
	}
	select {
	case <-w.done:
	case <-ctx.Done():
	}
	return nil
}

func winKeyboardProc(nCode, wParam, lParam uintptr) uintptr {
	if int32(nCode) >= 0 && lParam != 0 {
		kb := (*kbdLLHookStruct)(unsafe.Add(unsafe.Pointer(nil), int(lParam)))
		down := wParam == wmKeyDown || wParam == wmSysKeyDown
		up := wParam == wmKeyUp || wParam == wmSysKeyUp
		if down || up {
			activeHookMu.Lock()
			w := activeHook
			activeHookMu.Unlock()
			if w != nil {
				if w.handleKey(uint16(kb.VkCode), down) {
					return 1
				}
			}
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, nCode, wParam, lParam)
	return r
}

func (w *winF24Watcher) handleKey(vk uint16, down bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !down {
		delete(w.pressed, uint32(vk))
		return false
	}
	if w.pressed[uint32(vk)] {
		// Suppress autorepeat for voice / synthetic trigger keys (DOM-12).
		return vk == vkF5 || vk == vkF24
	}
	w.pressed[uint32(vk)] = true

	switch {
	case vk == vkF5 || vk == vkF24:
		select {
		case w.ch <- struct{}{}:
		default:
		}
		return false
	case vk >= PhraseKeyBase && vk < PhraseKeyBase+PhraseSlots:
		select {
		case w.phrases <- int(vk - PhraseKeyBase + 1):
		default:
		}
		return true
	case vk == PickerKey:
		select {
		case w.picker <- struct{}{}:
		default:
		}
		return true
	case vk >= AgentActionBase && vk < AgentActionBase+AgentActionSlots:
		select {
		case w.actions <- int(vk - AgentActionBase):
		default:
		}
		return true
	default:
		return false
	}
}
