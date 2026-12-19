package remap

import (
	"testing"

	"github.com/yi-nology/open-voice-bridge/internal/config"
)

func TestImportRealSayAllMarketCodexFixture(t *testing.T) {
	// Verbatim fixture matching GetSayAll/sayall-market/examples/profiles/codex-ten-key-mac.sayall.
	fixture := `{
  "format": "sayall-transfer",
  "website": "https://sayall.app/market/",
  "github": "https://github.com/GetSayAll/sayall-market",
  "packageID": "com.getsayall.candidate.codex-ten-key",
  "version": "0.1.5",
  "exportPurpose": "share",
  "schemaVersion": "1.0",
  "type": "buttonProfile",
  "profile": {
    "id": "com.getsayall.candidate.codex-ten-key",
    "name": "Codex",
    "remoteModel": "xiaomi-remote-2-pro",
    "mode": "automatic",
    "applicationBundleIdentifiers": ["com.openai.codex"],
    "bindings": [
      {"controlID": "down", "gesture": "singlePress", "target": {"kind": "shortcut", "referenceID": "codex.down"}},
      {"controlID": "left", "gesture": "singlePress", "target": {"kind": "shortcut", "referenceID": "codex.left"}},
      {"controlID": "right", "gesture": "singlePress", "target": {"kind": "shortcut", "referenceID": "codex.right"}},
      {"controlID": "ok", "gesture": "singlePress", "target": {"kind": "shortcut", "referenceID": "codex.ok"}},
      {"controlID": "back", "gesture": "singlePress", "target": {"kind": "shortcut", "referenceID": "codex.back"}},
      {"controlID": "home", "gesture": "singlePress", "target": {"kind": "disabled"}},
      {"controlID": "volume-up", "gesture": "singlePress", "target": {"kind": "host", "actionID": "pageUp"}},
      {"controlID": "volume-down", "gesture": "singlePress", "target": {"kind": "host", "actionID": "pageDown"}},
      {"controlID": "power", "gesture": "singlePress", "target": {"kind": "shortcut", "referenceID": "codex.power"}}
    ]
  },
  "dependencies": {
    "macros": [],
    "shortcuts": [
      {"id": "codex.left", "displayName": "上一个侧栏项目", "keyCode": 33, "keyLabel": "[", "modifiers": ["option", "command"]},
      {"id": "codex.right", "displayName": "下一个侧栏项目", "keyCode": 30, "keyLabel": "]", "modifiers": ["option", "command"]},
      {"id": "codex.down", "displayName": "在会话中查找", "keyCode": 3, "keyLabel": "F", "modifiers": ["command"]},
      {"id": "codex.ok", "displayName": "提交 / 确认", "keyCode": 36, "keyLabel": "Return", "modifiers": []},
      {"id": "codex.back", "displayName": "删除字符", "keyCode": 51, "keyLabel": "Backspace", "modifiers": []},
      {"id": "codex.power", "displayName": "取消 / 关闭", "keyCode": 53, "keyLabel": "Esc", "modifiers": []}
    ],
    "focusTargets": [],
    "applications": []
  },
  "requirements": {
    "minimumRemoteMicVersion": "1.9.21",
    "minimumReaderVersion": "1.0",
    "capabilities": []
  }
}`
	imported, err := ImportSayAllPackage([]byte(fixture))
	if err != nil {
		t.Fatalf("ImportSayAllPackage(real fixture) error = %v", err)
	}
	if imported.Mapping["left"] != "macro(leftalt+leftmeta+[)" {
		t.Fatalf("left = %q, want macro(leftalt+leftmeta+[)", imported.Mapping["left"])
	}
	if imported.Mapping["right"] != "macro(leftalt+leftmeta+])" {
		t.Fatalf("right = %q, want macro(leftalt+leftmeta+])", imported.Mapping["right"])
	}
	if imported.Mapping["enter"] != "enter" || imported.Mapping["back"] != "backspace" || imported.Mapping["power"] != "esc" {
		t.Fatalf("unexpected mapping: %+v", imported.Mapping)
	}
	if imported.Mapping["volumeup"] != "macro(pageup)" || imported.Mapping["volumedown"] != "macro(pagedown)" {
		t.Fatalf("unexpected volume mapping: %+v", imported.Mapping)
	}

	// Round-trip export preserves multi-gesture bindings and never leaks __name__.
	custom := MergeDefaults(map[string]string{
		"__name__": "ShouldNotLeak",
		"home":     "esc | double(phrase1) | long(seq(freefall(toggle)))",
		"enter":    "native",
	})
	exported, err := ExportSayAllPackage("coding", "Coding", custom)
	if err != nil {
		t.Fatalf("ExportSayAllPackage: %v", err)
	}
	if containsBytes(exported, "__name__") {
		t.Fatalf("exported .sayall leaked __name__: %s", string(exported))
	}
	reimported, err := ImportSayAllPackage(exported)
	if err != nil {
		t.Fatalf("re-import exported .sayall: %v", err)
	}
	if reimported.Mapping["home"] != "esc | double(phrase1) | long(seq(freefall(toggle)))" {
		t.Fatalf("round-trip lost gesture binding: got %q", reimported.Mapping["home"])
	}
	if reimported.Mapping["enter"] != "native" {
		t.Fatalf("round-trip lost native enter: got %q", reimported.Mapping["enter"])
	}
}

func containsBytes(data []byte, sub string) bool {
	return len(sub) == 0 || (len(data) >= len(sub) && stringContains(string(data), sub))
}

func stringContains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestSayAllBuiltinPresetsValidate(t *testing.T) {
	for _, preset := range config.SayAllBuiltinPresets() {
		if err := Validate(MergeDefaults(preset.Mapping)); err != nil {
			t.Fatalf("builtin preset %q failed Validate: %v", preset.ID, err)
		}
	}
}
