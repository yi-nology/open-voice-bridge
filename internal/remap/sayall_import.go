package remap

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// sayallTransferPackage mirrors the portable `sayall-transfer 1.0` JSON schema
// published by GetSayAll/sayall-market so users can import community/official
// `.sayall` button profiles directly into xiaoyao and export xiaoyao profiles
// back in `.sayall` format.
type sayallTransferPackage struct {
	Format        string                 `json:"format"`
	SchemaVersion string                 `json:"schemaVersion"`
	PackageID     string                 `json:"packageID"`
	Version       string                 `json:"version"`
	Type          string                 `json:"type"`
	ExportPurpose string                 `json:"exportPurpose,omitempty"`
	Profile       *sayallButtonProfile   `json:"profile,omitempty"`
	Macros        map[string]sayallMacro `json:"macros,omitempty"`
	Requirements  *sayallRequirements    `json:"requirements,omitempty"`
}

type sayallRequirements struct {
	RemoteModels []string `json:"remoteModels,omitempty"`
	MinClient    string   `json:"minimumClientVersion,omitempty"`
}

type sayallButtonProfile struct {
	ID          string                     `json:"id"`
	Name        string                     `json:"name"`
	Description string                     `json:"description,omitempty"`
	Platform    string                     `json:"platform,omitempty"`
	Bindings    map[string]json.RawMessage `json:"bindings,omitempty"`
}

type sayallMacro struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Steps []string `json:"steps,omitempty"`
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
	"ok": "enter", "enter": "enter", "select": "enter", "center": "enter",
	"back": "back", "return": "back",
	"home": "home", "homepage": "home",
	"volumeup": "volumeup", "volup": "volumeup",
	"volumedown": "volumedown", "voldown": "volumedown",
	"mute": "grave", "menu": "compose", "tv": "grave",
	"voice": "f5", "mic": "f5", "assistant": "f5",
}

// ImportSayAllPackage parses a `.sayall` JSON file (`sayall-transfer 1.0`) into
// a validated xiaoyao keymap profile.
func ImportSayAllPackage(data []byte) (ImportedSayAllProfile, error) {
	var pkg sayallTransferPackage
	if err := json.Unmarshal(data, &pkg); err != nil {
		return ImportedSayAllProfile{}, fmt.Errorf("parse .sayall json: %w", err)
	}
	if pkg.Format != "" && pkg.Format != "sayall-transfer" {
		return ImportedSayAllProfile{}, fmt.Errorf("unsupported .sayall format %q", pkg.Format)
	}
	if pkg.Profile == nil {
		return ImportedSayAllProfile{}, fmt.Errorf(".sayall package missing profile section")
	}
	mapping := map[string]string{"f5": "f24"}
	var skipped []string
	for rawKey, rawAction := range pkg.Profile.Bindings {
		key, ok := normalizeSayAllKey(rawKey)
		if !ok {
			skipped = append(skipped, rawKey)
			continue
		}
		action, ok := convertSayAllAction(rawAction, pkg.Macros)
		if !ok {
			skipped = append(skipped, rawKey)
			continue
		}
		mapping[key] = action
	}
	mapping = MergeDefaults(mapping)
	if err := Validate(mapping); err != nil {
		return ImportedSayAllProfile{}, fmt.Errorf("converted .sayall profile invalid: %w", err)
	}
	sort.Strings(skipped)
	id := strings.TrimSpace(pkg.Profile.ID)
	if id == "" {
		id = strings.TrimSpace(pkg.PackageID)
	}
	if id == "" {
		id = "imported-sayall"
	}
	name := strings.TrimSpace(pkg.Profile.Name)
	if name == "" {
		name = id
	}
	return ImportedSayAllProfile{
		ID:          sanitizeProfileID(id),
		Name:        name,
		Description: strings.TrimSpace(pkg.Profile.Description),
		Mapping:     mapping,
		Skipped:     skipped,
	}, nil
}

// ExportSayAllPackage serializes a xiaoyao keymap profile into a portable
// `sayall-transfer 1.0` `.sayall` JSON document.
func ExportSayAllPackage(id, name string, mapping map[string]string) ([]byte, error) {
	normalizedID := sanitizeProfileID(id)
	if name == "" {
		name = normalizedID
	}
	bindings := make(map[string]json.RawMessage, len(mapping))
	keys := make([]string, 0, len(mapping))
	for k := range mapping {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := strings.TrimSpace(mapping[k])
		switch {
		case v == "" || v == "noop":
			bindings[k] = json.RawMessage(`"disabled"`)
		case strings.HasPrefix(v, "macro(") && strings.HasSuffix(v, ")"):
			body := strings.TrimSuffix(strings.TrimPrefix(v, "macro("), ")")
			parts := strings.Split(body, "+")
			enc, _ := json.Marshal(map[string]any{"type": "shortcut", "keys": parts})
			bindings[k] = enc
		default:
			enc, _ := json.Marshal(map[string]any{"type": "key", "key": v})
			bindings[k] = enc
		}
	}
	pkg := sayallTransferPackage{
		Format:        "sayall-transfer",
		SchemaVersion: "1.0",
		PackageID:     "xiaoyao." + normalizedID,
		Version:       "1.0.0",
		Type:          "buttonProfile",
		ExportPurpose: "personalBackup",
		Profile: &sayallButtonProfile{
			ID:       normalizedID,
			Name:     name,
			Platform: "linux",
			Bindings: bindings,
		},
	}
	return json.MarshalIndent(pkg, "", "  ")
}

func normalizeSayAllKey(raw string) (string, bool) {
	clean := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), "_", ""))
	clean = strings.ReplaceAll(clean, "-", "")
	k, ok := sayallKeyAliases[clean]
	return k, ok
}

func convertSayAllAction(raw json.RawMessage, macros map[string]sayallMacro) (string, bool) {
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		return mapSayAllActionString(str, macros)
	}
	var obj struct {
		Type   string   `json:"type"`
		Key    string   `json:"key"`
		Action string   `json:"action"`
		Macro  string   `json:"macro"`
		Keys   []string `json:"keys"`
		Steps  []string `json:"steps"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return "", false
	}
	t := strings.ToLower(strings.TrimSpace(obj.Type))
	switch t {
	case "disabled", "none", "noop":
		return "noop", true
	case "shortcut", "hotkey", "macro":
		keys := obj.Keys
		if len(keys) == 0 && obj.Macro != "" {
			if m, ok := macros[obj.Macro]; ok {
				keys = m.Steps
			}
		}
		if len(keys) == 0 {
			keys = obj.Steps
		}
		if len(keys) > 0 {
			return convertSayAllChord(keys)
		}
	case "key", "builtin", "builtinaction", "media":
		target := obj.Key
		if target == "" {
			target = obj.Action
		}
		if target != "" {
			return mapSayAllActionString(target, macros)
		}
	}
	return "", false
}

func mapSayAllActionString(s string, macros map[string]sayallMacro) (string, bool) {
	clean := strings.TrimSpace(s)
	lower := strings.ToLower(clean)
	switch lower {
	case "", "disabled", "none", "noop":
		return "noop", true
	case "builtin:pageup", "pageup", "page_up":
		return "macro(pageup)", true
	case "builtin:pagedown", "pagedown", "page_down":
		return "macro(pagedown)", true
	case "builtin:hide", "hide":
		return "macro(leftctrl+h)", true
	case "leftctrl", "ctrl":
		return "macro(leftctrl)", true
	}
	if m, ok := macros[clean]; ok && len(m.Steps) > 0 {
		return convertSayAllChord(m.Steps)
	}
	if strings.Contains(clean, "+") {
		return convertSayAllChord(strings.Split(clean, "+"))
	}
	if _, ok := ActionCodes[lower]; ok {
		return lower, true
	}
	if _, ok := MacroTokens[lower]; ok {
		return lower, true
	}
	if strings.HasPrefix(lower, "macro(") || strings.HasPrefix(lower, "seq(") {
		if validateAction(clean) == nil {
			return clean, true
		}
	}
	return "", false
}

func convertSayAllChord(parts []string) (string, bool) {
	var out []string
	for _, p := range parts {
		tok := mapSayAllToken(p)
		if tok == "" {
			return "", false
		}
		out = append(out, tok)
	}
	if len(out) == 0 {
		return "", false
	}
	return "macro(" + strings.Join(out, "+") + ")", true
}

func mapSayAllToken(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "cmd", "command", "meta", "super", "win", "leftmeta", "rightmeta":
		return "leftmeta"
	case "ctrl", "control", "leftctrl", "rightctrl":
		return "leftctrl"
	case "alt", "opt", "option", "leftalt", "rightalt":
		return "leftalt"
	case "shift", "leftshift", "rightshift":
		return "leftshift"
	case "return", "enter":
		return "enter"
	case "esc", "escape":
		return "esc"
	case "del", "delete", "backspace":
		return "backspace"
	case "pgup", "pageup", "page_up":
		return "pageup"
	case "pgdn", "pagedown", "page_down":
		return "pagedown"
	case "space", "tab":
		return s
	}
	if _, ok := MacroTokens[s]; ok {
		return s
	}
	return ""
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
