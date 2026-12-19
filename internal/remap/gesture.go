package remap

import (
	"strings"
	"sync"
	"time"

	oeerrors "github.com/oekit/pkg/errors"
)

const (
	DefaultDoubleTapWindow = 300 * time.Millisecond
	DefaultLongPressDelay  = 500 * time.Millisecond
)

// GestureBinding holds up to three gesture actions for one physical remote key
// (single tap, double tap, long press — matching GetSayAll/remote-mic-app-windows).
// Empty strings mean that gesture is unbound (no-op).
type GestureBinding struct {
	Single string
	Double string
	Long   string
}

// HasMultiGesture reports whether this mapping uses double or long press
// (plain single-only keys bypass the gesture timer entirely for zero latency).
func (g GestureBinding) HasMultiGesture() bool {
	return g.Double != "" || g.Long != ""
}

// ParseGestureBinding parses a single action ("esc") or a pipe-separated
// multi-gesture binding such as:
//   - "double(macro(leftctrl+c))"
//   - "long(seq(freefall(toggle)))"
//   - "esc | double(phrase1) | long(seq(freefall(toggle)))"
func ParseGestureBinding(action string) (GestureBinding, error) {
	trimmed := strings.TrimSpace(action)
	if trimmed == "" || trimmed == "native" || trimmed == "noop" {
		return GestureBinding{Single: trimmed}, nil
	}
	if !strings.Contains(trimmed, "|") {
		if kind, inner, ok := parseGestureWrapper(trimmed); ok {
			if err := validateAtomicAction(inner); err != nil {
				return GestureBinding{}, err
			}
			if kind == "double" {
				return GestureBinding{Double: inner}, nil
			}
			return GestureBinding{Long: inner}, nil
		}
		return GestureBinding{Single: trimmed}, nil
	}
	var binding GestureBinding
	parts := strings.Split(trimmed, "|")
	for _, part := range parts {
		token := strings.TrimSpace(part)
		if token == "" {
			continue
		}
		if kind, inner, ok := parseGestureWrapper(token); ok {
			if err := validateAtomicAction(inner); err != nil {
				return GestureBinding{}, err
			}
			switch kind {
			case "double":
				if binding.Double != "" {
					return GestureBinding{}, oeerrors.New("duplicate double() gesture")
				}
				binding.Double = inner
			case "long":
				if binding.Long != "" {
					return GestureBinding{}, oeerrors.New("duplicate long() gesture")
				}
				binding.Long = inner
			}
			continue
		}
		if err := validateAtomicAction(token); err != nil {
			return GestureBinding{}, err
		}
		if binding.Single != "" {
			return GestureBinding{}, oeerrors.New("duplicate single gesture")
		}
		binding.Single = token
	}
	if binding.Single == "" && binding.Double == "" && binding.Long == "" {
		return GestureBinding{}, oeerrors.New("empty gesture binding")
	}
	return binding, nil
}

func parseGestureWrapper(token string) (kind, inner string, ok bool) {
	for _, prefix := range []string{"double(", "long("} {
		if strings.HasPrefix(token, prefix) && strings.HasSuffix(token, ")") {
			kind = strings.TrimSuffix(prefix, "(")
			inner = strings.TrimSpace(token[len(prefix) : len(token)-1])
			if inner != "" {
				return kind, inner, true
			}
		}
	}
	return "", "", false
}

type keyGestureState struct {
	binding    GestureBinding
	longTimer  *time.Timer
	dblTimer   *time.Timer
	longFired  bool
	dblFired   bool
	waitDouble bool
	pressed    bool
	gen        uint64
}

// GestureEngine runs per-key single/double/long timers and invokes emit(inner)
// with the resolved action string. Generation counters prevent ABA races when
// a key is re-pressed or Reset() runs right as a timer fires.
type GestureEngine struct {
	mu       sync.Mutex
	states   map[string]*keyGestureState
	dblWin   time.Duration
	longWin  time.Duration
	onAction func(inner string)
}

func NewGestureEngine(dblWin, longWin time.Duration, onAction func(string)) *GestureEngine {
	if dblWin <= 0 {
		dblWin = DefaultDoubleTapWindow
	}
	if longWin <= 0 {
		longWin = DefaultLongPressDelay
	}
	return &GestureEngine{
		states:   map[string]*keyGestureState{},
		dblWin:   dblWin,
		longWin:  longWin,
		onAction: onAction,
	}
}

// Handle processes one evdev key transition (1=press, 2=repeat, 0=release) for
// a multi-gesture binding. Repeat events are suppressed so held keys fire the
// long-press action exactly once.
func (g *GestureEngine) Handle(key string, binding GestureBinding, value int) {
	switch value {
	case 1:
		g.onPress(key, binding)
	case 0:
		g.onRelease(key)
	}
}

// Reset cancels all pending gesture timers and invalidates any in-flight timer
// callbacks (called on keymap apply, capture enter/exit, and daemon Close).
func (g *GestureEngine) Reset() {
	g.mu.Lock()
	for k, st := range g.states {
		st.gen++
		st.pressed = false
		st.waitDouble = false
		st.longFired = false
		st.dblFired = false
		if st.longTimer != nil {
			st.longTimer.Stop()
			st.longTimer = nil
		}
		if st.dblTimer != nil {
			st.dblTimer.Stop()
			st.dblTimer = nil
		}
		delete(g.states, k)
	}
	g.mu.Unlock()
}

func (g *GestureEngine) onPress(key string, binding GestureBinding) {
	g.mu.Lock()
	st := g.states[key]
	if st == nil {
		st = &keyGestureState{}
		g.states[key] = st
	}
	// Deduplicate held-key autorepeat (value=1 without an intervening release)
	// so holding a key does not reset longTimer or fire doublePress.
	if st.pressed {
		g.mu.Unlock()
		return
	}
	st.pressed = true
	st.binding = binding
	st.longFired = false
	st.gen++
	myGen := st.gen

	// Second press inside the double-tap window fires the double action now.
	if st.waitDouble {
		st.waitDouble = false
		st.dblFired = true
		if st.dblTimer != nil {
			st.dblTimer.Stop()
			st.dblTimer = nil
		}
		dbl := binding.Double
		g.mu.Unlock()
		if dbl != "" && g.onAction != nil {
			g.onAction(dbl)
		}
		return
	}

	if binding.Long != "" {
		if st.longTimer != nil {
			st.longTimer.Stop()
		}
		longDelay := g.longWin
		st.longTimer = time.AfterFunc(longDelay, func() {
			g.mu.Lock()
			cur := g.states[key]
			if cur == nil || cur.gen != myGen || !cur.pressed || cur.binding.Long == "" {
				g.mu.Unlock()
				return
			}
			cur.longFired = true
			cur.longTimer = nil
			cur.waitDouble = false
			if cur.dblTimer != nil {
				cur.dblTimer.Stop()
				cur.dblTimer = nil
			}
			longAction := cur.binding.Long
			g.mu.Unlock()
			if g.onAction != nil {
				g.onAction(longAction)
			}
		})
	}
	g.mu.Unlock()
}

func (g *GestureEngine) onRelease(key string) {
	g.mu.Lock()
	st := g.states[key]
	if st == nil || !st.pressed {
		g.mu.Unlock()
		return
	}
	st.pressed = false
	st.gen++
	myGen := st.gen

	if st.longTimer != nil {
		st.longTimer.Stop()
		st.longTimer = nil
	}
	if st.longFired {
		st.longFired = false
		g.mu.Unlock()
		return
	}
	if st.dblFired {
		st.dblFired = false
		g.mu.Unlock()
		return
	}
	binding := st.binding
	// If a double-tap binding exists, defer Single until the window expires.
	if binding.Double != "" {
		st.waitDouble = true
		dblWin := g.dblWin
		st.dblTimer = time.AfterFunc(dblWin, func() {
			g.mu.Lock()
			cur := g.states[key]
			if cur == nil || cur.gen != myGen || !cur.waitDouble {
				g.mu.Unlock()
				return
			}
			cur.waitDouble = false
			cur.dblTimer = nil
			single := cur.binding.Single
			g.mu.Unlock()
			if single != "" && g.onAction != nil {
				g.onAction(single)
			}
		})
		g.mu.Unlock()
		return
	}
	single := binding.Single
	g.mu.Unlock()
	if single != "" && g.onAction != nil {
		g.onAction(single)
	}
}
