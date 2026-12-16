package paste

import "strings"

const (
	vkBack    = 0x08
	vkTab     = 0x09
	vkReturn  = 0x0D
	vkShift   = 0x10
	vkControl = 0x11
	vkMenu    = 0x12 // Alt
	vkEscape  = 0x1B
	vkSpace   = 0x20
	vkPrior   = 0x21 // PageUp
	vkNext    = 0x22 // PageDown
	vkEnd     = 0x23
	vkHome    = 0x24
	vkLeft    = 0x25
	vkUp      = 0x26
	vkRight   = 0x27
	vkDown    = 0x28
	vkDelete  = 0x2E
	vkLWin    = 0x5B
	vkF1      = 0x70
)

// windowsKeyCombo translates a friendly combo string ("ctrl+c", "ctrl+shift+p",
// "enter", "alt+left", "f5") into Windows virtual-key codes (modifiers first,
// primary key last). Pure function so unit tests verify every mapping on all OSes.
func windowsKeyCombo(combo string) ([]uint16, bool) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(combo)), "+")
	if len(parts) == 0 {
		return nil, false
	}
	var mods []uint16
	seenMod := map[uint16]bool{}
	addMod := func(vk uint16) {
		if !seenMod[vk] {
			seenMod[vk] = true
			mods = append(mods, vk)
		}
	}
	for _, mod := range parts[:len(parts)-1] {
		switch strings.TrimSpace(mod) {
		case "ctrl", "control", "leftctrl", "rightctrl":
			addMod(vkControl)
		case "alt", "option", "leftalt", "rightalt":
			addMod(vkMenu)
		case "shift", "leftshift", "rightshift":
			addMod(vkShift)
		case "win", "super", "meta", "cmd", "leftmeta", "rightmeta":
			addMod(vkLWin)
		default:
			return nil, false
		}
	}
	key := strings.TrimSpace(parts[len(parts)-1])
	vk, ok := windowsVKForKey(key)
	if !ok {
		return nil, false
	}
	return append(mods, vk), true
}

func windowsVKForKey(key string) (uint16, bool) {
	switch key {
	case "enter", "return":
		return vkReturn, true
	case "esc", "escape":
		return vkEscape, true
	case "tab":
		return vkTab, true
	case "space":
		return vkSpace, true
	case "backspace":
		return vkBack, true
	case "delete", "del":
		return vkDelete, true
	case "home":
		return vkHome, true
	case "end":
		return vkEnd, true
	case "pageup", "pgup":
		return vkPrior, true
	case "pagedown", "pgdn":
		return vkNext, true
	case "up":
		return vkUp, true
	case "down":
		return vkDown, true
	case "left":
		return vkLeft, true
	case "right":
		return vkRight, true
	case "ctrl", "control":
		return vkControl, true
	case "alt":
		return vkMenu, true
	case "shift":
		return vkShift, true
	case "win", "super", "meta", "leftmeta":
		return vkLWin, true
	}
	if len(key) == 1 {
		c := key[0]
		if c >= 'a' && c <= 'z' {
			return uint16(c - 'a' + 'A'), true
		}
		if c >= '0' && c <= '9' {
			return uint16(c), true
		}
	}
	if strings.HasPrefix(key, "f") && len(key) >= 2 && len(key) <= 3 {
		n := 0
		valid := true
		for i := 1; i < len(key); i++ {
			if key[i] < '0' || key[i] > '9' {
				valid = false
				break
			}
			n = n*10 + int(key[i]-'0')
		}
		if valid && n >= 1 && n <= 24 {
			return uint16(vkF1 + n - 1), true
		}
	}
	return 0, false
}
