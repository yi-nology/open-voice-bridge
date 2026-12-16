// Package text applies user dictionary corrections and voice snippets.
package text

import (
	"regexp"
	"sort"
	"strings"

	oeerrors "github.com/oekit/pkg/errors"

	"github.com/yi-nology/open-voice-bridge/internal/config"
)

type compiledAppDict struct {
	class   string
	pattern *regexp.Regexp
	repls   map[string]string
}

type Rules struct {
	pattern  *regexp.Regexp
	repls    map[string]string // lowercased From -> To (literal)
	appDicts []compiledAppDict
	snippets map[string]string
	// phraseTexts keeps snippet texts in config order so the phrase actions
	// (phrase1..phrase8) can address them by position.
	phraseTexts []string
	// commands maps exact command utterances to key combos; nil when the
	// feature is off (语音命令).
	commands map[string]string
}

func Validate(cfg config.TextConfig) error {
	for _, item := range cfg.Dictionary {
		if strings.TrimSpace(item.From) == "" {
			return oeerrors.New("dictionary entry has empty 'from'")
		}
	}
	for _, item := range cfg.Snippets {
		if strings.TrimSpace(item.Trigger) == "" {
			return oeerrors.New("snippet has empty trigger")
		}
		if strings.TrimSpace(item.Text) == "" {
			return oeerrors.New("snippet has empty text")
		}
	}
	return nil
}

// commandUtterance canonicalises a command word for exact matching: trim
// surrounding space and one trailing punctuation run ("复制。" fires as "复制").
func commandUtterance(in string) string {
	return strings.TrimRight(strings.TrimSpace(in), "。！？!?.、，,~… ")
}

// Command reports the key combo bound to an exact command utterance.
func (r *Rules) Command(utterance string) (string, bool) {
	if r == nil || len(r.commands) == 0 {
		return "", false
	}
	combo, ok := r.commands[commandUtterance(utterance)]
	return combo, ok && combo != ""
}

func New(cfg config.TextConfig) (*Rules, error) {
	if err := Validate(cfg); err != nil {
		return nil, err
	}
	var commands map[string]string
	if cfg.CommandsEnabled {
		commands = make(map[string]string, len(cfg.Commands))
		for spoken, combo := range cfg.Commands {
			key := commandUtterance(spoken)
			if key == "" || strings.TrimSpace(combo) == "" {
				continue
			}
			commands[key] = strings.TrimSpace(combo)
		}
		if len(commands) == 0 {
			commands = nil
		}
	}
	var appDicts []compiledAppDict
	for _, rule := range cfg.AppDictRules {
		cls := strings.ToLower(strings.TrimSpace(rule.Class))
		if cls == "" || len(rule.Dictionary) == 0 {
			continue
		}
		p, r := compileDictionary(rule.Dictionary)
		if p != nil {
			appDicts = append(appDicts, compiledAppDict{class: cls, pattern: p, repls: r})
		}
	}
	pattern, repls := compileDictionary(cfg.Dictionary)
	snippets := map[string]string{}
	phraseTexts := make([]string, 0, len(cfg.Snippets))
	for _, item := range cfg.Snippets {
		snippets[normalizeTrigger(item.Trigger)] = item.Text
		phraseTexts = append(phraseTexts, item.Text)
	}
	return &Rules{pattern: pattern, repls: repls, appDicts: appDicts, snippets: snippets, phraseTexts: phraseTexts, commands: commands}, nil
}

func compileDictionary(entries []config.Replacement) (*regexp.Regexp, map[string]string) {
	seen := map[string]string{}
	for _, item := range entries {
		seen[strings.TrimSpace(item.From)] = item.To
	}
	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	// Longest first: at each position the longest entry wins.
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	quoted := make([]string, 0, len(keys))
	repls := make(map[string]string, len(keys))
	for _, key := range keys {
		quoted = append(quoted, regexp.QuoteMeta(key))
		repls[strings.ToLower(key)] = seen[key]
	}
	if len(quoted) == 0 {
		return nil, repls
	}
	return regexp.MustCompile("(?i)(" + strings.Join(quoted, "|") + ")"), repls
}

// SnippetAt returns the phrase bound to slot n (1-based), which is what the
// phrase1..phrase8 key actions insert. It reports false when the slot is out
// of range so an unbound key stays a no-op instead of pasting junk.
func (r *Rules) SnippetAt(slot int) (string, bool) {
	if r == nil || slot < 1 || slot > len(r.phraseTexts) {
		return "", false
	}
	return r.phraseTexts[slot-1], true
}

func (r *Rules) Snippet(input string) (string, bool) {
	if r == nil {
		return "", false
	}
	value, ok := r.snippets[normalizeTrigger(input)]
	return value, ok
}

// Dictionary rewrites the recognised sentence. Replacements are inserted
// literally — "$1" in a target is the characters, not a capture reference —
// and each span is rewritten once (DOM-10).
func (r *Rules) Dictionary(input string) string {
	if r == nil || r.pattern == nil {
		return input
	}
	return r.pattern.ReplaceAllStringFunc(input, func(match string) string {
		if repl, ok := r.repls[strings.ToLower(match)]; ok {
			return repl
		}
		return match
	})
}

// DictionaryForApp applies the first matching per-app dictionary rule for
// windowClass (case-insensitive substring match), then falls back to the
// global dictionary for remaining terms.
func (r *Rules) DictionaryForApp(input, windowClass string) string {
	if r == nil {
		return input
	}
	cls := strings.ToLower(strings.TrimSpace(windowClass))
	out := input
	if cls != "" {
		for _, rule := range r.appDicts {
			if strings.Contains(cls, rule.class) {
				out = rule.pattern.ReplaceAllStringFunc(out, func(match string) string {
					if repl, ok := rule.repls[strings.ToLower(match)]; ok {
						return repl
					}
					return match
				})
				break
			}
		}
	}
	return r.Dictionary(out)
}

func normalizeTrigger(value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimRight(value, "。！？!?.,， ")
	value = strings.Join(strings.Fields(value), " ")
	return strings.ToLower(value)
}
