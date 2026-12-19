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
	vkApps    = 0x5D // Context menu
	vkLWin    = 0x5B
	vkF1      = 0x70
	vkF13     = 0x7C
	vkMute    = 0xAD
	vkVolDown = 0xAE
	vkVolUp   = 0xAF
	vkNextTrk = 0xB0
	vkPrevTrk = 0xB1
	vkPlayPau = 0xB3
	vkOEM1    = 0xBA // ;:
	vkOEMPlus = 0xBB // =+
	vkOEMComm = 0xBC // ,<
	vkOEMMin  = 0xBD // -_
	vkOEMPer  = 0xBE // .>
	vkOEM2    = 0xBF // /?
	vkOEM3    = 0xC0 // `~
	vkOEM4    = 0xDB // [{
	vkOEM5    = 0xDC // \|
	vkOEM6    = 0xDD // ]}
	vkOEM7    = 0xDE // '"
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
		m := strings.TrimSpace(mod)
		switch m {
		case "ctrl", "control", "leftctrl", "rightctrl":
			addMod(vkControl)
		case "alt", "option", "leftalt", "rightalt":
			addMod(vkMenu)
		case "shift", "leftshift", "rightshift":
			addMod(vkShift)
		case "win", "super", "meta", "leftmeta", "rightmeta":
			addMod(vkLWin)
		case "cmd", "command":
			// Never fire Win+* (Win+R opens Run dialog); map macOS cmd to Ctrl on Windows.
			addMod(vkControl)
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
	case "space", " ":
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
	case "ctrl", "control", "leftctrl", "rightctrl", "cmd", "command":
		return vkControl, true
	case "alt", "option", "leftalt", "rightalt":
		return vkMenu, true
	case "shift", "leftshift", "rightshift":
		return vkShift, true
	case "win", "super", "meta", "leftmeta", "rightmeta":
		return vkLWin, true
	case "grave", "`":
		return vkOEM3, true
	case "menu", "apps":
		return vkApps, true
	case "volumeup":
		return vkVolUp, true
	case "volumedown":
		return vkVolDown, true
	case "mute":
		return vkMute, true
	case "playpause":
		return vkPlayPau, true
	case "nextsong":
		return vkNextTrk, true
	case "previoussong":
		return vkPrevTrk, true
	case ";":
		return vkOEM1, true
	case "=":
		return vkOEMPlus, true
	case ",":
		return vkOEMComm, true
	case "-":
		return vkOEMMin, true
	case ".":
		return vkOEMPer, true
	case "/":
		return vkOEM2, true
	case "[":
		return vkOEM4, true
	case `\`:
		return vkOEM5, true
	case "]":
		return vkOEM6, true
	case "'":
		return vkOEM7, true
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
