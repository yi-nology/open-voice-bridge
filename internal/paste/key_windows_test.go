package paste

import "testing"

func TestWindowsKeyComboCoversPunctuationAndSafeCmdMapping(t *testing.T) {
	// macOS cmd must map to Ctrl (never Win+R Run dialog).
	vks, ok := windowsKeyCombo("cmd+r")
	if !ok || len(vks) != 2 || vks[0] != vkControl || vks[1] != 'R' {
		t.Fatalf("cmd+r = (%v, %v), want [vkControl, 'R']", vks, ok)
	}
	// Real Windows super maps to LWin.
	vks, ok = windowsKeyCombo("super+d")
	if !ok || len(vks) != 2 || vks[0] != vkLWin || vks[1] != 'D' {
		t.Fatalf("super+d = (%v, %v), want [vkLWin, 'D']", vks, ok)
	}
	// Standalone modifier & punctuation.
	if vks, ok := windowsKeyCombo("leftctrl"); !ok || len(vks) != 1 || vks[0] != vkControl {
		t.Fatalf("leftctrl = (%v, %v)", vks, ok)
	}
	if vks, ok := windowsKeyCombo("alt+shift+["); !ok || len(vks) != 3 || vks[2] != vkOEM4 {
		t.Fatalf("alt+shift+[ = (%v, %v)", vks, ok)
	}
	if _, ok := windowsKeyCombo("badmod+a"); ok {
		t.Fatal("expected bad modifier to fail")
	}
}
