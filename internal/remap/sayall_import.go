package remap

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// sayall-transfer 1.0 portable package types matching
// GetSayAll/sayall-market/schemas/transfer-package.schema.json byte-for-byte
// (including additionalProperties: false constraints).

type sayallTransferPackage struct {
	Format        string                     `json:"format"`
	SchemaVersion string                     `json:"schemaVersion"`
	PackageID     string                     `json:"packageID"`
	Version       string                     `json:"version"`
	ExportPurpose string                     `json:"exportPurpose"`
	Type          string                     `json:"type"`
	Profile       *sayallButtonProfile       `json:"profile,omitempty"`
	Dependencies  *sayallDependencies        `json:"dependencies,omitempty"`
	Requirements  *sayallRequirements        `json:"requirements,omitempty"`
	Extensions    map[string]json.RawMessage `json:"extensions,omitempty"`
}

type sayallRequirements struct {
	MinimumRemoteMicVersion string   `json:"minimumRemoteMicVersion"`
	MinimumReaderVersion    string   `json:"minimumReaderVersion"`
	Capabilities            []string `json:"capabilities"`
}

type sayallDependencies struct {
	Macros       []sayallMacro    `json:"macros"`
	Shortcuts    []sayallShortcut `json:"shortcuts"`
	FocusTargets []any            `json:"focusTargets"`
	Applications []any            `json:"applications"`
}

type sayallShortcut struct {
	ID          string   `json:"id"`
	DisplayName string   `json:"displayName"`
	KeyCode     int      `json:"keyCode"`
	KeyLabel    string   `json:"keyLabel"`
	Modifiers   []string `json:"modifiers"`
}

type sayallMacro struct {
	ID     string            `json:"id"`
	Name   string            `json:"name,omitempty"`
	Steps  []json.RawMessage `json:"steps,omitempty"`
	StepMS int               `json:"stepDelayMilliseconds,omitempty"`
	InitMS int               `json:"initialDelayMilliseconds,omitempty"`
}

type sayallButtonProfile struct {
	ID                           string          `json:"id"`
	Name                         string          `json:"name"`
	RemoteModel                  string          `json:"remoteModel"`
	Mode                         string          `json:"mode"`
	ApplicationBundleIdentifiers []string        `json:"applicationBundleIdentifiers"`
	Bindings                     []sayallBinding `json:"bindings"`
}

type sayallBinding struct {
	ControlID string       `json:"controlID"`
	Gesture   string       `json:"gesture"`
	Target    sayallAction `json:"target"`
}

type sayallAction struct {
	Kind        string `json:"kind"`
	ReferenceID string `json:"referenceID,omitempty"`
	ActionID    string `json:"actionID,omitempty"`
}

// ImportedSayAllProfile is the converted keymap profile returned by
// ImportSayAllPackage.
type ImportedSayAllProfile struct {
	ID          string
	Name        string
	Description string
	Mapping     map[string]string
	Skipped     []string
}

var sayallKeyAliases = map[string]string{
	"power": "power", "shutdown": "power", "powerbutton": "power",
	"up": "up", "dpadup": "up", "arrowup": "up",
	"down": "down", "dpaddown": "down", "arrowdown": "down",
	"left": "left", "dpadleft": "left", "arrowleft": "left",
	"right": "right", "dpadright": "right", "arrowright": "right",
	"ok": "enter", "enter": "enter", "return": "enter", "select": "enter", "center": "enter",
	"back": "back", "returnkey": "back",
	"home": "home", "homepage": "home",
	"volume-up": "volumeup", "volume_up": "volumeup", "volumeup": "volumeup", "volup": "volumeup",
	"volume-down": "volumedown", "volume_down": "volumedown", "volumedown": "volumedown", "voldown": "volumedown",
	"mute": "grave", "tv": "grave", "grave": "grave",
	"menu": "compose", "voice": "f5", "mic": "f5", "assistant": "f5",
}

var builtinProfileIDs = map[string]bool{
	"coding": true, "media": true, "minimal": true, "custom": true,
}

// ImportSayAllPackage parses a `sayall-transfer 1.0` `.sayall` JSON document
// (matching GetSayAll/sayall-market/schemas/transfer-package.schema.json) into
// a validated xiaoyao multi-gesture keymap profile.
func ImportSayAllPackage(data []byte) (ImportedSayAllProfile, error) {
	var pkg sayallTransferPackage
	if err := json.Unmarshal(data, &pkg); err != nil {
		return ImportedSayAllProfile{}, fmt.Errorf("parse .sayall json: %w", err)
	}
	if pkg.Format != "sayall-transfer" {
		return ImportedSayAllProfile{}, fmt.Errorf("unsupported .sayall format %q (expected sayall-transfer)", pkg.Format)
	}
	if pkg.Type != "" && pkg.Type != "buttonProfile" {
		return ImportedSayAllProfile{}, fmt.Errorf("unsupported .sayall type %q (expected buttonProfile)", pkg.Type)
	}
	if pkg.Profile == nil {
		return ImportedSayAllProfile{}, fmt.Errorf(".sayall package missing profile section")
	}

	shortcuts := map[string]sayallShortcut{}
	macros := map[string]sayallMacro{}
	if pkg.Dependencies != nil {
		for _, s := range pkg.Dependencies.Shortcuts {
			shortcuts[s.ID] = s
		}
		for _, m := range pkg.Dependencies.Macros {
			macros[m.ID] = m
		}
	}

	var singles, doubles, longs map[string]string = map[string]string{}, map[string]string{}, map[string]string{}
	var skipped []string
	for _, b := range pkg.Profile.Bindings {
		key, ok := normalizeSayAllKey(b.ControlID)
		if !ok {
			skipped = append(skipped, b.ControlID)
			continue
		}
		switch strings.ToLower(strings.TrimSpace(b.Target.Kind)) {
		case "inherit":
			continue
		case "disabled", "none", "noop":
			// Explicit disabled only overrides singlePress if no other gesture bound.
			if strings.EqualFold(b.Gesture, "singlePress") {
				if _, has := singles[key]; !has {
					singles[key] = "noop"
				}
			}
			continue
		}
		action, ok := resolveSayAllTarget(b.Target, shortcuts, macros)
		if !ok {
			skipped = append(skipped, b.ControlID)
			continue
		}
		switch strings.ToLower(strings.TrimSpace(b.Gesture)) {
		case "", "singlepress", "single", "tap":
			singles[key] = action
		case "doublepress", "double":
			doubles[key] = action
		case "longpress", "long":
			longs[key] = action
		default:
			skipped = append(skipped, b.ControlID)
		}
	}

	mapping := map[string]string{"f5": "f24"}
	allKeys := map[string]bool{}
	for k := range singles {
		allKeys[k] = true
	}
	for k := range doubles {
		allKeys[k] = true
	}
	for k := range longs {
		allKeys[k] = true
	}
	for k := range allKeys {
		b := GestureBinding{Single: singles[k], Double: doubles[k], Long: longs[k]}
		if b.Double != "" || b.Long != "" {
			if b.Single == "noop" {
				b.Single = ""
			}
			mapping[k] = formatGestureBinding(b)
		} else if b.Single != "" {
			mapping[k] = b.Single
		}
	}
	mapping = MergeDefaults(mapping)
	if err := Validate(mapping); err != nil {
		return ImportedSayAllProfile{}, fmt.Errorf("converted .sayall profile invalid: %w", err)
	}
	sort.Strings(skipped)
	skipped = compactUnique(skipped)

	id := strings.TrimSpace(pkg.Profile.ID)
	if id == "" {
		id = strings.TrimSpace(pkg.PackageID)
	}
	if id == "" {
		id = "imported-sayall"
	}
	sanitizedID := sanitizeProfileID(id)
	if builtinProfileIDs[sanitizedID] {
		sanitizedID = "sayall-" + sanitizedID
	}
	name := strings.TrimSpace(pkg.Profile.Name)
	if name == "" {
		name = id
	}
	return ImportedSayAllProfile{
		ID:      sanitizedID,
		Name:    name,
		Mapping: mapping,
		Skipped: skipped,
	}, nil
}

func formatGestureBinding(b GestureBinding) string {
	var parts []string
	if b.Single != "" && b.Single != "native" {
		parts = append(parts, b.Single)
	} else if b.Single == "native" {
		parts = append(parts, "noop")
	}
	if b.Double != "" {
		parts = append(parts, "double("+b.Double+")")
	}
	if b.Long != "" {
		parts = append(parts, "long("+b.Long+")")
	}
	return strings.Join(parts, " | ")
}

// ExportSayAllPackage serializes a xiaoyao keymap profile into a schema-valid
// `sayall-transfer 1.0` `.sayall` JSON document (`exportPurpose: "share"`,
// `type: "buttonProfile"`, `requirements`, `dependencies`, and `bindings`
// array matching GetSayAll/sayall-market/schemas/transfer-package.schema.json).
func ExportSayAllPackage(id, name string, mapping map[string]string) ([]byte, error) {
	normalizedID := sanitizeProfileID(id)
	if builtinProfileIDs[normalizedID] {
		normalizedID = "xiaoyao-" + normalizedID
	}
	pkgID := normalizedID
	if !strings.HasPrefix(pkgID, "xiaoyao.") && !strings.HasPrefix(pkgID, "xiaoyao-") {
		pkgID = "xiaoyao." + pkgID
	}
	if name == "" {
		name = normalizedID
	}
	bindings := make([]sayallBinding, 0, len(mapping))
	shortcuts := make([]sayallShortcut, 0, len(mapping))
	// Export canonical remote control keys in stable order so legacy alias
	// keys (e.g. homepage/nextsong) never overwrite canonical bindings.
	canonicalKeys := []string{
		"up", "down", "left", "right", "enter", "back", "home",
		"volumeup", "volumedown", "power", "compose", "grave", "f5",
	}

	addShortcutBinding := func(controlID, gesture, displayName, action string) {
		sc := sayallShortcutFromAction(normalizedID, controlID, gesture, displayName, action)
		shortcuts = append(shortcuts, sc)
		bindings = append(bindings, sayallBinding{
			ControlID: controlID,
			Gesture:   gesture,
			Target: sayallAction{
				Kind:        "shortcut",
				ReferenceID: sc.ID,
			},
		})
	}

	for _, k := range canonicalKeys {
		raw, exists := mapping[k]
		if !exists {
			continue
		}
		controlID := exportControlID(k)
		if controlID == "" {
			continue
		}
		raw = strings.TrimSpace(raw)
		binding, err := ParseGestureBinding(raw)
		if err != nil {
			addShortcutBinding(controlID, "singlePress", k, raw)
			continue
		}
		if binding.Single == "" || binding.Single == "noop" {
			if binding.Double == "" && binding.Long == "" {
				bindings = append(bindings, sayallBinding{
					ControlID: controlID,
					Gesture:   "singlePress",
					Target:    sayallAction{Kind: "disabled"},
				})
			}
		} else if binding.Single != "native" {
			addShortcutBinding(controlID, "singlePress", k, binding.Single)
		}
		if binding.Double != "" {
			addShortcutBinding(controlID, "doublePress", k+" double", binding.Double)
		}
		if binding.Long != "" {
			addShortcutBinding(controlID, "longPress", k+" long", binding.Long)
		}
	}

	pkg := sayallTransferPackage{
		Format:        "sayall-transfer",
		SchemaVersion: "1.0",
		PackageID:     pkgID,
		Version:       "1.0.0",
		ExportPurpose: "share",
		Type:          "buttonProfile",
		Profile: &sayallButtonProfile{
			ID:                           pkgID,
			Name:                         name,
			RemoteModel:                  "xiaomi-remote-2-pro",
			Mode:                         "manual",
			ApplicationBundleIdentifiers: []string{},
			Bindings:                     bindings,
		},
		Dependencies: &sayallDependencies{
			Macros:       []sayallMacro{},
			Shortcuts:    shortcuts,
			FocusTargets: []any{},
			Applications: []any{},
		},
		Requirements: &sayallRequirements{
			MinimumRemoteMicVersion: "1.9.21",
			MinimumReaderVersion:    "1.0",
			Capabilities:            []string{},
		},
	}
	return json.MarshalIndent(pkg, "", "  ")
}

func exportControlID(key string) string {
	switch key {
	case "enter":
		return "ok"
	case "volumeup":
		return "volume-up"
	case "volumedown":
		return "volume-down"
	case "compose":
		return "menu"
	case "grave":
		return "tv"
	case "f5":
		return "voice"
	case "power", "up", "down", "left", "right", "back", "home":
		return key
	default:
		return key
	}
}

func sayallShortcutFromAction(profileID, controlID, gesture, displayName, action string) sayallShortcut {
	sc := sayallShortcut{
		ID:          "xiaoyao." + profileID + "." + sanitizeProfileID(controlID) + "." + gesture,
		DisplayName: displayName,
		KeyCode:     0,
		KeyLabel:    action,
		Modifiers:   []string{},
	}
	if codes, ok := MacroTokenCodes(action); ok {
		var mods []string
		keyPart := ""
		for _, c := range codes {
			switch c {
			case 29:
				mods = append(mods, "control")
			case 42, 54:
				mods = append(mods, "shift")
			case 56, 100:
				mods = append(mods, "option")
			case 125, 126:
				mods = append(mods, "command")
			default:
				keyPart = keyLabelForCode(c)
			}
		}
		if keyPart != "" {
			sc.KeyLabel = keyPart
			sc.KeyCode = macKeyCodeForToken(keyPart)
			sc.Modifiers = mods
		}
	} else if _, ok := ActionKeyCode(action); ok {
		sc.KeyLabel = strings.ToLower(strings.TrimSpace(action))
		sc.KeyCode = macKeyCodeForToken(action)
	} else {
		sc.KeyCode = 49
	}
	return sc
}

func keyLabelForCode(code int) string {
	for name, c := range MacroTokens {
		if c == code && len(name) == 1 {
			return strings.ToUpper(name)
		}
	}
	switch code {
	case 28:
		return "Return"
	case 1:
		return "Esc"
	case 15:
		return "Tab"
	case 57:
		return "Space"
	case 14:
		return "Backspace"
	case 111:
		return "Delete"
	case 104:
		return "PageUp"
	case 109:
		return "PageDown"
	case 103:
		return "Up"
	case 108:
		return "Down"
	case 105:
		return "Left"
	case 106:
		return "Right"
	case 26:
		return "["
	case 27:
		return "]"
	case 12:
		return "-"
	case 13:
		return "="
	case 51:
		return ","
	case 52:
		return "."
	case 53:
		return "/"
	case 39:
		return ";"
	case 40:
		return "'"
	case 41:
		return "`"
	case 43:
		return `\`
	default:
		for i := 1; i <= 12; i++ {
			if code == MacroTokens["f"+strconv.Itoa(i)] {
				return "F" + strconv.Itoa(i)
			}
		}
		return strconv.Itoa(code)
	}
}

func normalizeSayAllKey(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	lower := strings.ToLower(trimmed)
	if k, ok := sayallKeyAliases[lower]; ok {
		return k, true
	}
	compact := strings.ReplaceAll(strings.ReplaceAll(lower, "_", ""), "-", "")
	k, ok := sayallKeyAliases[compact]
	return k, ok
}

func resolveSayAllTarget(target sayallAction, shortcuts map[string]sayallShortcut, macros map[string]sayallMacro) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(target.Kind)) {
	case "host":
		return mapSayAllHostAction(target.ActionID)
	case "shortcut":
		sc, ok := shortcuts[target.ReferenceID]
		if !ok {
			return "", false
		}
		return convertSayAllShortcut(sc)
	case "macro":
		m, ok := macros[target.ReferenceID]
		if !ok {
			return "", false
		}
		return convertSayAllMacro(m, macros)
	case "application":
		if strings.TrimSpace(target.ReferenceID) != "" {
			return "seq(open(" + strings.TrimSpace(target.ReferenceID) + "))", true
		}
	}
	return "", false
}

func convertSayAllShortcut(sc sayallShortcut) (string, bool) {
	rawLabel := strings.TrimSpace(sc.KeyLabel)
	lowerLabel := strings.ToLower(rawLabel)
	if len(sc.Modifiers) == 0 {
		if _, ok := ActionCodes[lowerLabel]; ok {
			return lowerLabel, true
		}
		if strings.HasPrefix(lowerLabel, "macro(") || strings.HasPrefix(lowerLabel, "seq(") {
			if validateAction(rawLabel) == nil {
				return rawLabel, true
			}
		}
	}
	mods := make([]string, 0, len(sc.Modifiers))
	for _, m := range sc.Modifiers {
		if tok := mapSayAllModifier(m); tok != "" {
			mods = append(mods, tok)
		}
	}
	keyTok := mapSayAllKeyLabel(rawLabel)
	if keyTok == "" {
		keyTok = mapMacKeyCode(sc.KeyCode)
	}
	if keyTok == "" {
		return "", false
	}
	if len(mods) == 0 {
		if _, ok := ActionCodes[keyTok]; ok {
			return keyTok, true
		}
		if _, ok := MacroTokens[keyTok]; ok {
			return "macro(" + keyTok + ")", true
		}
		return "", false
	}
	parts := append(mods, keyTok)
	return "macro(" + strings.Join(parts, "+") + ")", true
}

func convertSayAllMacro(m sayallMacro, macros map[string]sayallMacro) (string, bool) {
	var seqParts []string
	for i, rawStep := range m.Steps {
		var step struct {
			Action     string          `json:"action"`
			Parameters json.RawMessage `json:"parameters"`
		}
		if err := json.Unmarshal(rawStep, &step); err != nil {
			continue
		}
		if i > 0 && m.StepMS > 0 && m.StepMS <= 2000 {
			seqParts = append(seqParts, strconv.Itoa(m.StepMS))
		}
		switch step.Action {
		case "wait":
			var p struct {
				DurationMilliseconds int `json:"durationMilliseconds"`
			}
			if json.Unmarshal(step.Parameters, &p) == nil && p.DurationMilliseconds > 0 {
				ms := p.DurationMilliseconds
				if ms > 2000 {
					ms = 2000
				}
				seqParts = append(seqParts, strconv.Itoa(ms))
			}
		case "sendKeyboardShortcut":
			var p struct {
				Key                string   `json:"key"`
				Modifiers          []string `json:"modifiers"`
				ShortcutProfileKey string   `json:"shortcutProfileKey"`
			}
			if json.Unmarshal(step.Parameters, &p) != nil {
				continue
			}
			if p.ShortcutProfileKey != "" {
				if sc, ok := macros[p.ShortcutProfileKey]; ok {
					if sub, ok := convertSayAllMacro(sc, macros); ok {
						seqParts = append(seqParts, sub)
					}
				}
				continue
			}
			if act, ok := convertSayAllShortcut(sayallShortcut{KeyLabel: p.Key, Modifiers: p.Modifiers}); ok {
				seqParts = append(seqParts, act)
			}
		case "builtInAction":
			var p struct {
				BuiltInAction string `json:"builtInAction"`
			}
			if json.Unmarshal(step.Parameters, &p) == nil {
				if act, ok := mapSayAllHostAction(p.BuiltInAction); ok {
					seqParts = append(seqParts, act)
				}
			}
		case "openURL":
			var p struct {
				URLString string `json:"urlString"`
			}
			if json.Unmarshal(step.Parameters, &p) == nil && strings.TrimSpace(p.URLString) != "" {
				seqParts = append(seqParts, "open("+strings.TrimSpace(p.URLString)+")")
			}
		}
	}
	if len(seqParts) == 0 {
		return "", false
	}
	if len(seqParts) == 1 {
		return seqParts[0], true
	}
	return "seq(" + strings.Join(seqParts, ", ") + ")", true
}

func mapSayAllHostAction(actionID string) (string, bool) {
	switch strings.TrimSpace(actionID) {
	case "escape":
		return "esc", true
	case "returnKey":
		return "enter", true
	case "commandReturn":
		return "macro(leftctrl+enter)", true
	case "shiftReturn":
		return "macro(leftshift+enter)", true
	case "commandCopy":
		return "macro(leftctrl+c)", true
	case "commandPaste":
		return "macro(leftctrl+v)", true
	case "commandClose":
		return "macro(leftctrl+w)", true
	case "commandQuit":
		return "macro(leftctrl+q)", true
	case "commandCut":
		return "macro(leftctrl+x)", true
	case "commandSelectAll":
		return "macro(leftctrl+a)", true
	case "commandUndo":
		return "macro(leftctrl+z)", true
	case "commandRedo":
		return "macro(leftctrl+leftshift+z)", true
	case "commandFind":
		return "macro(leftctrl+f)", true
	case "commandSave":
		return "macro(leftctrl+s)", true
	case "commandDelete":
		return "delete", true
	case "deleteBackward":
		return "backspace", true
	case "arrowUp", "mouseMoveUp":
		return "macro(up)", true
	case "arrowDown", "mouseMoveDown":
		return "macro(down)", true
	case "arrowLeft", "mouseMoveLeft":
		return "macro(left)", true
	case "arrowRight", "mouseMoveRight":
		return "macro(right)", true
	case "pageUp", "scrollUp", "scrollToTop":
		return "macro(pageup)", true
	case "pageDown", "scrollDown", "scrollToBottom":
		return "macro(pagedown)", true
	case "showDesktop":
		return "macro(leftmeta+d)", true
	case "appSwitcher":
		return "macro(leftalt+tab)", true
	case "contextMenu":
		return "compose", true
	case "volumeUp":
		return "volumeup", true
	case "volumeDown":
		return "volumedown", true
	case "volumeMute":
		return "mute", true
	case "playPause":
		return "playpause", true
	case "previousCommandLeft":
		return "previoussong", true
	case "nextCommandRight":
		return "nextsong", true
	case "focusInput":
		return "enter", true
	case "toggleLongRecording", "openRemoteMic":
		return "f24", true
	case "openCommonPhrases":
		return "phrase-picker", true
	}
	if strings.HasPrefix(actionID, "open") {
		if app := mapSayAllAppTarget(actionID); app != "" {
			return "seq(open(" + app + "))", true
		}
	}
	return "", false
}

func mapSayAllAppTarget(actionID string) string {
	switch actionID {
	case "openCodex":
		return "codex"
	case "openClaude":
		return "claude"
	case "openCmux":
		return "cmux"
	case "openWeChat", "openWeCom":
		return "wechat"
	case "openCursor":
		return "cursor"
	case "openSlack":
		return "slack"
	case "openNeteaseMusic":
		return "neteasemusic"
	case "openChrome":
		return "google-chrome"
	case "openZed":
		return "zed"
	default:
		return ""
	}
}

func mapSayAllModifier(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "command", "cmd", "meta", "leftmeta":
		return "leftmeta"
	case "control", "ctrl", "leftctrl":
		return "leftctrl"
	case "option", "opt", "alt", "leftalt":
		return "leftalt"
	case "shift", "leftshift":
		return "leftshift"
	case "fn":
		return ""
	}
	return ""
}

func mapSayAllKeyLabel(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "return", "enter":
		return "enter"
	case "esc", "escape":
		return "esc"
	case "tab":
		return "tab"
	case "space", " ":
		return "space"
	case "backspace":
		return "backspace"
	case "delete", "forwarddelete", "del":
		return "delete"
	case "pgup", "pageup", "page_up":
		return "pageup"
	case "pgdn", "pagedown", "page_down":
		return "pagedown"
	case "up", "arrowup":
		return "up"
	case "down", "arrowdown":
		return "down"
	case "left", "arrowleft":
		return "left"
	case "right", "arrowright":
		return "right"
	}
	if len(s) == 1 {
		if _, ok := MacroTokens[s]; ok {
			return s
		}
	}
	if strings.HasPrefix(s, "f") && len(s) <= 3 {
		if _, ok := MacroTokens[s]; ok {
			return s
		}
	}
	return ""
}

func mapMacKeyCode(code int) string {
	switch code {
	case 0:
		return "a"
	case 1:
		return "s"
	case 2:
		return "d"
	case 3:
		return "f"
	case 4:
		return "h"
	case 5:
		return "g"
	case 6:
		return "z"
	case 7:
		return "x"
	case 8:
		return "c"
	case 9:
		return "v"
	case 11:
		return "b"
	case 12:
		return "q"
	case 13:
		return "w"
	case 14:
		return "e"
	case 15:
		return "r"
	case 16:
		return "y"
	case 17:
		return "t"
	case 18:
		return "1"
	case 19:
		return "2"
	case 20:
		return "3"
	case 21:
		return "4"
	case 22:
		return "6"
	case 23:
		return "5"
	case 25:
		return "9"
	case 26:
		return "7"
	case 27:
		return "-"
	case 28:
		return "8"
	case 29:
		return "0"
	case 30:
		return "]"
	case 31:
		return "o"
	case 32:
		return "u"
	case 33:
		return "["
	case 34:
		return "i"
	case 35:
		return "p"
	case 36:
		return "enter"
	case 37:
		return "l"
	case 38:
		return "j"
	case 39:
		return "'"
	case 40:
		return "k"
	case 41:
		return ";"
	case 42:
		return `\`
	case 43:
		return ","
	case 44:
		return "/"
	case 45:
		return "n"
	case 46:
		return "m"
	case 47:
		return "."
	case 48:
		return "tab"
	case 49:
		return "space"
	case 50:
		return "`"
	case 51:
		return "backspace"
	case 53:
		return "esc"
	case 96:
		return "f5"
	case 97:
		return "f6"
	case 98:
		return "f7"
	case 99:
		return "f3"
	case 100:
		return "f8"
	case 101:
		return "f9"
	case 103:
		return "f11"
	case 109:
		return "f10"
	case 111:
		return "f12"
	case 115:
		return "home"
	case 116:
		return "pageup"
	case 117:
		return "delete"
	case 119:
		return "end"
	case 121:
		return "pagedown"
	case 123:
		return "left"
	case 124:
		return "right"
	case 125:
		return "down"
	case 126:
		return "up"
	}
	return ""
}

func macKeyCodeForToken(tok string) int {
	for code := 0; code <= 127; code++ {
		if mapMacKeyCode(code) == strings.ToLower(tok) {
			return code
		}
	}
	return 0
}

func sanitizeProfileID(id string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(id)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "sayall-import"
	}
	if len(out) > 32 {
		out = out[:32]
	}
	return out
}

func compactUnique(items []string) []string {
	if len(items) <= 1 {
		return items
	}
	out := items[:1]
	for _, s := range items[1:] {
		if s != out[len(out)-1] {
			out = append(out, s)
		}
	}
	return out
}
