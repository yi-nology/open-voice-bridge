// Package remap replaces keyd with a small self-contained evdev/uinput
// remapper for the RC003 remote.
package remap

import (
	"encoding/json"
	"fmt"
	oeerrors "github.com/oekit/pkg/errors"

	"github.com/yi-nology/open-voice-bridge/internal/keys"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yi-nology/open-voice-bridge/internal/config"
	"github.com/yi-nology/open-voice-bridge/internal/core"
	"github.com/yi-nology/open-voice-bridge/internal/fsutil"
)

var SourceCodes = map[string]int{
	"power": 116, "f5": 63, "up": 103, "down": 108, "left": 105,
	"right": 106, "enter": 28, "back": 158, "home": 102,
	"compose": 127, "grave": 41, "volumeup": 115, "volumedown": 114,
	"ok": 352, "homepage": 172, "menu": 139, "playpause": 164,
	"nextsong": 163, "previoussong": 165, "mute": 113, "siri": 0,
}

var ActionCodes = map[string]int{
	"esc": 1, "enter": 28, "tab": 15, "space": 57, "backspace": 14,
	"delete": 111, "leftmeta": 125, "rightmeta": 126, "compose": 127,
	"menu": 139, "playpause": 164, "nextsong": 163, "previoussong": 165,
	"volumeup": 115, "volumedown": 114, "mute": 113, "f24": 194,
	// phrase1..phrase8 are the common-phrase triggers (SayAll 对标). They are
	// injected as F13–F20, the same kind of private signal the voice key
	// already uses (F24): the agent's evdev watcher turns them into "insert
	// the nth phrase", and desktops map them to bare F-keys nothing binds.
	"phrase1": 183, "phrase2": 184, "phrase3": 185, "phrase4": 186,
	"phrase5": 187, "phrase6": 188, "phrase7": 189, "phrase8": 190,
	// phrase-picker opens the overlay that lists the phrases (F21): the
	// agent broadcasts it and the desktop/phone UIs offer the pick.
	"phrase-picker": 191,
}

var MacroTokens = map[string]int{
	"leftalt": 56, "rightalt": 100, "leftctrl": 29, "rightctrl": 97,
	"leftshift": 42, "rightshift": 54, "leftmeta": 125, "rightmeta": 126,
	"tab": 15, "enter": 28, "esc": 1, "space": 57, "backspace": 14,
	"delete": 111, "compose": 127, "menu": 139,
	"volumeup": 115, "volumedown": 114, "mute": 113,
	"playpause": 164, "nextsong": 163, "previoussong": 165,
	"a": 30, "b": 48, "c": 46, "d": 32, "e": 18, "f": 33, "g": 34,
	"h": 35, "i": 23, "j": 36, "k": 37, "l": 38, "m": 50, "n": 49,
	"o": 24, "p": 25, "q": 16, "r": 19, "s": 31, "t": 20, "u": 22,
	"v": 47, "w": 17, "x": 45, "y": 21, "z": 44,
	"0": 11, "1": 2, "2": 3, "3": 4, "4": 5, "5": 6, "6": 7,
	"7": 8, "8": 9, "9": 10,
	"[": 26, "]": 27, "-": 12, "=": 13, ";": 39, "'": 40, "`": 41,
	"\\": 43, ",": 51, ".": 52, "/": 53, "pageup": 104, "pagedown": 109,
	"up": 103, "down": 108, "left": 105, "right": 106,
	"f1": 59, "f2": 60, "f3": 61, "f4": 62, "f5": 63, "f6": 64,
	"f7": 65, "f8": 66, "f9": 67, "f10": 68, "f11": 87, "f12": 88,
}

func MergeDefaults(mapping map[string]string) map[string]string {
	out := core.CopyMapping(config.DefaultKeymap)
	for key, value := range mapping {
		out[key] = value
	}
	return out
}

func Validate(mapping map[string]string) error {
	for key, action := range mapping {
		if _, ok := SourceCodes[key]; !ok {
			return oeerrors.Newf("unknown key %q", key)
		}
		if err := validateAction(action); err != nil {
			return oeerrors.Wrap(err, fmt.Sprintf("key %q", key))
		}
	}
	return nil
}

func validateAction(action string) error {
	if strings.Contains(action, "|") || strings.HasPrefix(action, "double(") || strings.HasPrefix(action, "long(") {
		_, err := ParseGestureBinding(action)
		return err
	}
	return validateAtomicAction(action)
}

func validateAtomicAction(action string) error {
	if strings.Contains(action, "|") || strings.HasPrefix(action, "double(") || strings.HasPrefix(action, "long(") {
		return oeerrors.Newf("nested or invalid gesture action %q", action)
	}
	switch action {
	case "", "native", "noop":
		return nil
	}
	if _, ok := ActionCodes[action]; ok {
		return nil
	}
	if strings.HasPrefix(action, "macro(") && strings.HasSuffix(action, ")") {
		tokens := macroTokens(action)
		if len(tokens) == 0 {
			return oeerrors.Newf("empty macro")
		}
		for _, token := range tokens {
			if _, ok := MacroTokens[token]; !ok {
				return oeerrors.Newf("unknown macro token %q", token)
			}
		}
		return nil
	}
	if strings.HasPrefix(action, "seq(") {
		_, err := ParseSeq(action)
		return err
	}
	return oeerrors.Newf("unknown action %q", action)
}

func macroTokens(action string) []string {
	body := strings.TrimSuffix(strings.TrimPrefix(action, "macro("), ")")
	parts := strings.Split(body, "+")
	tokens := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			tokens = append(tokens, part)
		}
	}
	return tokens
}

func ActionKeyCode(action string) (int, bool) {
	code, ok := ActionCodes[action]
	return code, ok
}

// isTriggerCode reports whether a code is a private signal for the agent's
// evdev watcher (F24 opens a capture, phrase1..8 insert a common phrase)
// rather than a key for the focused app. The watcher accepts only value=1, so
// these must never be re-tapped on autorepeat.
func isTriggerCode(code int) bool {
	switch code {
	case ActionCodes["f24"], ActionCodes["phrase1"], ActionCodes["phrase2"],
		ActionCodes["phrase3"], ActionCodes["phrase4"], ActionCodes["phrase5"],
		ActionCodes["phrase6"], ActionCodes["phrase7"], ActionCodes["phrase8"]:
		return true
	}
	return false
}

func MacroTokenCodes(action string) ([]int, bool) {
	if !strings.HasPrefix(action, "macro(") || !strings.HasSuffix(action, ")") {
		return nil, false
	}
	tokens := macroTokens(action)
	if len(tokens) == 0 {
		return nil, false
	}
	codes := make([]int, 0, len(tokens))
	for _, token := range tokens {
		code, ok := MacroTokens[token]
		if !ok {
			return nil, false
		}
		codes = append(codes, code)
	}
	return codes, true
}

// injectWhitelist lists the logical keys a phone remote may inject. It is a
// deliberate subset of SourceCodes: only navigation and media keys the virtual
// remote exposes, never arbitrary bindings.
var injectWhitelist = map[string]bool{
	"up": true, "down": true, "left": true, "right": true,
	"enter": true, "back": true, "home": true, "menu": true,
	"volumeup": true, "volumedown": true, "mute": true, "playpause": true,
	"compose": true, "grave": true, "f5": true,
}

// powerInjectKey stays out of injectWhitelist: logind acts on KEY_POWER, so
// injecting it can shut the host down. cmdInject is open to any peer that
// passed the socket group check, which makes this list the only boundary —
// power needs an explicit opt-in (phone.allow_power_key, ARC-12).
const powerInjectKey = "power"

// InjectAllowed reports whether a logical key name may be injected remotely.
func InjectAllowed(name string, allowPower bool) bool {
	if name == powerInjectKey {
		return allowPower
	}
	return injectWhitelist[name]
}

// InjectKeyCode resolves an allowed logical key to its evdev source code.
// Disallowed or unknown names return ok=false so callers reject them.
func InjectKeyCode(name string, allowPower bool) (int, bool) {
	if !InjectAllowed(name, allowPower) {
		return 0, false
	}
	code, ok := SourceCodes[name]
	if !ok {
		return 0, false
	}
	return code, true
}

func SourceName(code int) string {
	for name, candidate := range SourceCodes {
		if candidate == code {
			return name
		}
	}
	return fmt.Sprintf("KEY_%d", code)
}

// sourceKeyNames is the reverse of SourceCodes: the logical keys the profile
// actually declares. Code 0 (siri's reserved placeholder) is not a key.
var sourceKeyNames = func() map[int]string {
	out := make(map[int]string, len(SourceCodes))
	for name, code := range SourceCodes {
		if code == 0 {
			continue
		}
		out[code] = name
	}
	return out
}()

// SourceKeyName resolves an evdev code to the profile's logical key. Unknown
// codes report false and must not be forwarded: the remapper grabs the device,
// so a code the keymap never names would be typed straight into the focused
// window. The voice key's HID report arrives as digit usages, which is how
// "1212111112" used to land in the user's editor.
func SourceKeyName(code int) (string, bool) {
	name, ok := sourceKeyNames[code]
	return name, ok
}

func Load(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return core.CopyMapping(config.DefaultKeymap), nil
	}
	if err != nil {
		return nil, err
	}
	var mapping map[string]string
	if err := json.Unmarshal(data, &mapping); err != nil {
		return nil, oeerrors.Wrap(err, "parse mapping")
	}
	mapping = MergeDefaults(mapping)
	if err := Validate(mapping); err != nil {
		return nil, err
	}
	return mapping, nil
}

func Save(path string, mapping map[string]string) error {
	mapping = MergeDefaults(mapping)
	if err := Validate(mapping); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(mapping, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(path, append(data, '\n'), 0o600)
}

func ConfigText(mapping map[string]string) string {
	mapping = MergeDefaults(mapping)
	keys := make([]string, 0, len(mapping))
	for key := range mapping {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	ordered := make(map[string]string, len(mapping))
	for _, key := range keys {
		ordered[key] = mapping[key]
	}
	data, _ := json.MarshalIndent(ordered, "", "  ")
	return string(data)
}

// SeqStep is one stage of a seq(...) combo action (SayAll 组合动作): either a
// pause, a set of key codes tapped together, or an agent step the root
// daemon must never run itself (type/open — the applier rewrites those into
// synthetic keys the user-level agent watches, S3).
type SeqStep struct {
	Delay time.Duration
	Codes []int
	// Agent is "" for plain steps, else "type" or "open" with Arg payload.
	Agent string
	Arg   string
}

// AgentAction is a deferred step the agent executes on the user side; the
// type lives in core (core 类型迁移).
type AgentAction = core.AgentAction

// AgentActionBase/AgentActionSlots live in internal/keys: the remapper
// presses these synthetic keys and the agent watches the same range.
const (
	AgentActionBase  = keys.AgentActionBase
	AgentActionSlots = keys.AgentActionSlots
)

// splitSeqTokens splits a seq body on top-level commas so payloads like
// type(你好，世界) keep their punctuation.
func splitSeqTokens(body string) []string {
	var parts []string
	depth := 0
	start := 0
	for index, r := range body {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
			if depth < 0 {
				return []string{body}
			}
		case ',':
			if depth == 0 {
				parts = append(parts, body[start:index])
				start = index + 1
			}
		}
	}
	return append(parts, body[start:])
}

// seqCall matches "name(payload)" and reports the payload.
func seqCall(token, name string) (string, bool) {
	if !strings.HasPrefix(token, name+"(") || !strings.HasSuffix(token, ")") {
		return "", false
	}
	return strings.TrimSuffix(strings.TrimPrefix(token, name+"("), ")"), true
}

// ParseSeq interprets "seq(up, 40, macro(leftctrl+c), enter)" into ordered
// steps. Tokens use the same action vocabulary as single mappings; bare
// integers are pauses in milliseconds (0..2000). "type(text)" and "open(app)"
// defer to the agent (S3); "agent(n)" is what the applier rewrites them into.
func ParseSeq(action string) ([]SeqStep, error) {
	if !strings.HasPrefix(action, "seq(") || !strings.HasSuffix(action, ")") {
		return nil, oeerrors.New("not a seq action")
	}
	body := strings.TrimSuffix(strings.TrimPrefix(action, "seq("), ")")
	parts := splitSeqTokens(body)
	steps := make([]SeqStep, 0, len(parts))
	for _, part := range parts {
		token := strings.TrimSpace(part)
		if token == "" {
			continue
		}
		if inner, ok := seqCall(token, "type"); ok {
			steps = append(steps, SeqStep{Agent: "type", Arg: inner})
			continue
		}
		if inner, ok := seqCall(token, "open"); ok {
			steps = append(steps, SeqStep{Agent: "open", Arg: inner})
			continue
		}
		if inner, ok := seqCall(token, "freefall"); ok {
			mode := strings.ToLower(strings.TrimSpace(inner))
			switch mode {
			case "start", "stop", "toggle", "clear":
			default:
				return nil, oeerrors.Newf("seq step %q: freefall action must be start, stop, toggle, or clear", token)
			}
			steps = append(steps, SeqStep{Agent: "freefall", Arg: mode})
			continue
		}
		if inner, ok := seqCall(token, "agent"); ok {
			slot, err := strconv.Atoi(inner)
			if err != nil || slot < 0 || slot >= AgentActionSlots {
				return nil, oeerrors.Newf("seq step %q: bad agent slot", token)
			}
			steps = append(steps, SeqStep{Codes: []int{AgentActionBase + slot}})
			continue
		}
		if ms, err := strconv.Atoi(token); err == nil {
			if ms < 0 || ms > 2000 {
				return nil, oeerrors.Newf("seq delay %d out of range 0..2000", ms)
			}
			steps = append(steps, SeqStep{Delay: time.Duration(ms) * time.Millisecond})
			continue
		}
		if strings.HasPrefix(token, "macro(") && strings.HasSuffix(token, ")") {
			codes, ok := MacroTokenCodes(token)
			if !ok || len(codes) == 0 {
				return nil, oeerrors.Newf("seq step %q: bad macro", token)
			}
			steps = append(steps, SeqStep{Codes: codes})
			continue
		}
		code, ok := ActionKeyCode(token)
		if !ok {
			code, ok = SourceCodes[token]
		}
		if !ok {
			return nil, oeerrors.Newf("seq step %q: unknown action", token)
		}
		steps = append(steps, SeqStep{Codes: []int{code}})
	}
	if len(steps) == 0 {
		return nil, oeerrors.New("empty seq")
	}
	return steps, nil
}

// RewriteAgentActions swaps every type()/open() step in the mapping's seq
// actions for agent(n) keys the daemon can press, and reports what each slot
// means. Identical payloads share a slot. The caller keeps the original
// mapping for config and hands the rewritten one to the remapper, so the
// root daemon never launches apps or types text itself (S3).
func RewriteAgentActions(mapping map[string]string) (map[string]string, map[int]AgentAction) {
	rewritten := make(map[string]string, len(mapping))
	actions := map[int]AgentAction{}
	slots := map[AgentAction]int{}
	used := 0
	// Sorted, not map order: the slot numbers end up in the rewritten keymap
	// and in the actions the agent binds, so the same input must always
	// produce the same output.
	keys := make([]string, 0, len(mapping))
	for key := range mapping {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		action := strings.TrimSpace(mapping[key])
		if !strings.HasPrefix(action, "seq(") || !strings.HasSuffix(action, ")") {
			rewritten[key] = action
			continue
		}
		body := strings.TrimSuffix(strings.TrimPrefix(action, "seq("), ")")
		parts := splitSeqTokens(body)
		changed := false
		for index, part := range parts {
			token := strings.TrimSpace(part)
			kind := ""
			if strings.HasPrefix(token, "type(") {
				kind = "type"
			} else if strings.HasPrefix(token, "open(") {
				kind = "open"
			} else if strings.HasPrefix(token, "freefall(") {
				kind = "freefall"
			}
			if kind == "" {
				continue
			}
			arg, ok := seqCall(token, kind)
			if !ok || strings.TrimSpace(arg) == "" {
				continue
			}
			step := AgentAction{Kind: kind, Arg: arg}
			slot, seen := slots[step]
			if !seen {
				if used >= AgentActionSlots {
					continue
				}
				slot = used
				used++
				slots[step] = slot
				actions[slot] = step
			}
			parts[index] = "agent(" + strconv.Itoa(slot) + ")"
			changed = true
		}
		if changed {
			for index := range parts {
				parts[index] = strings.TrimSpace(parts[index])
			}
			rewritten[key] = "seq(" + strings.Join(parts, ", ") + ")"
		} else {
			rewritten[key] = action
		}
	}
	return rewritten, actions
}
