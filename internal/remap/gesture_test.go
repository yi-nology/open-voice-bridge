package remap

import (
	"sync"
	"testing"
	"time"
)

func TestParseGestureBinding(t *testing.T) {
	b, err := ParseGestureBinding("esc")
	if err != nil || b.HasMultiGesture() || b.Single != "esc" {
		t.Fatalf("single binding = %+v err=%v", b, err)
	}

	b, err = ParseGestureBinding("double(macro(leftctrl+c))")
	if err != nil || !b.HasMultiGesture() || b.Single != "" || b.Double != "macro(leftctrl+c)" {
		t.Fatalf("double binding = %+v err=%v", b, err)
	}

	b, err = ParseGestureBinding("esc | double(phrase1) | long(seq(freefall(toggle)))")
	if err != nil || b.Single != "esc" || b.Double != "phrase1" || b.Long != "seq(freefall(toggle))" {
		t.Fatalf("combined binding = %+v err=%v", b, err)
	}

	if err := Validate(map[string]string{"home": "double(phrase-picker)"}); err != nil {
		t.Fatalf("Validate(double) failed: %v", err)
	}
	if err := Validate(map[string]string{"home": "esc | long(phrase-picker)"}); err != nil {
		t.Fatalf("Validate(single|long) failed: %v", err)
	}
	if err := Validate(map[string]string{"home": "double(bogus)"}); err == nil {
		t.Fatal("expected invalid inner action inside double() to fail")
	}
	// Regression: malformed gesture strings must return an error, never recurse
	// infinitely or accept nested gestures.
	for _, bad := range []string{"|", "||", " | ", "double(long(esc))", "esc | enter", "double(esc) | double(enter)"} {
		if err := Validate(map[string]string{"home": bad}); err == nil {
			t.Errorf("Validate(%q) succeeded, expected error", bad)
		}
	}
}

func TestGestureEngineSingleDoubleLong(t *testing.T) {
	var mu sync.Mutex
	var fired []string
	eng := NewGestureEngine(40*time.Millisecond, 60*time.Millisecond, func(inner string) {
		mu.Lock()
		fired = append(fired, inner)
		mu.Unlock()
	})
	defer eng.Reset()

	binding := GestureBinding{Single: "esc", Double: "phrase1", Long: "phrase-picker"}

	// 1. Short tap -> Single
	eng.Handle("home", binding, 1)
	eng.Handle("home", binding, 0)
	time.Sleep(80 * time.Millisecond)

	// 2. Double tap -> Double
	eng.Handle("home", binding, 1)
	eng.Handle("home", binding, 0)
	time.Sleep(15 * time.Millisecond)
	eng.Handle("home", binding, 1)
	eng.Handle("home", binding, 0)
	time.Sleep(80 * time.Millisecond)

	// 3. Long hold -> Long (fires once, release does not fire Single)
	eng.Handle("home", binding, 1)
	eng.Handle("home", binding, 2) // autorepeat ignored
	time.Sleep(90 * time.Millisecond)
	eng.Handle("home", binding, 0)
	time.Sleep(60 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(fired) != 3 || fired[0] != "esc" || fired[1] != "phrase1" || fired[2] != "phrase-picker" {
		t.Fatalf("fired = %v, want [esc phrase1 phrase-picker]", fired)
	}
}
