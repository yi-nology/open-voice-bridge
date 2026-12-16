package remap

import (
	"testing"

	"github.com/yi-nology/open-voice-bridge/internal/config"
)

func TestImportAndExportSayAllPackageRoundTrip(t *testing.T) {
	sample := `{
  "format": "sayall-transfer",
  "schemaVersion": "1.0",
  "packageID": "sayall.codex.mac",
  "version": "1.0.14",
  "type": "buttonProfile",
  "profile": {
    "id": "codex-mac",
    "name": "Codex",
    "platform": "macOS",
    "bindings": {
      "up": "disabled",
      "down": {"type": "shortcut", "keys": ["cmd", "f"]},
      "left": {"type": "shortcut", "keys": ["opt", "cmd", "["]},
      "right": "builtin:pageDown",
      "ok": "return",
      "back": "backspace",
      "power": "esc",
      "volumeUp": "builtin:pageUp"
    }
  }
}`
	imported, err := ImportSayAllPackage([]byte(sample))
	if err != nil {
		t.Fatalf("ImportSayAllPackage: %v", err)
	}
	if imported.ID != "codex-mac" || imported.Name != "Codex" {
		t.Fatalf("unexpected meta: %+v", imported)
	}
	if imported.Mapping["down"] != "macro(leftmeta+f)" {
		t.Fatalf("down = %q, want macro(leftmeta+f)", imported.Mapping["down"])
	}
	if imported.Mapping["left"] != "macro(leftalt+leftmeta+[)" {
		t.Fatalf("left = %q, want macro(leftalt+leftmeta+[)", imported.Mapping["left"])
	}
	if imported.Mapping["right"] != "macro(pagedown)" {
		t.Fatalf("right = %q, want macro(pagedown)", imported.Mapping["right"])
	}
	if imported.Mapping["up"] != "noop" {
		t.Fatalf("up = %q, want noop", imported.Mapping["up"])
	}

	exported, err := ExportSayAllPackage("codex-linux", "Codex Linux", imported.Mapping)
	if err != nil {
		t.Fatalf("ExportSayAllPackage: %v", err)
	}
	reimported, err := ImportSayAllPackage(exported)
	if err != nil {
		t.Fatalf("re-import exported .sayall: %v", err)
	}
	if reimported.Mapping["down"] != "macro(leftmeta+f)" || reimported.Mapping["enter"] != "enter" {
		t.Fatalf("round-trip mismatch: %+v", reimported.Mapping)
	}
}

func TestSayAllBuiltinPresetsValidate(t *testing.T) {
	for _, preset := range config.SayAllBuiltinPresets() {
		if err := Validate(MergeDefaults(preset.Mapping)); err != nil {
			t.Fatalf("builtin preset %q failed Validate: %v", preset.ID, err)
		}
	}
}
