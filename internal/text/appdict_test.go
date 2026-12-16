package text

import (
	"testing"

	"github.com/yi-nology/open-voice-bridge/internal/config"
)

func TestDictionaryForAppOverridesGlobalAndFallsBack(t *testing.T) {
	rules, err := New(config.TextConfig{
		Dictionary: []config.Replacement{
			{From: "小遥", To: "小遥AI"},
			{From: "接口", To: "API"},
		},
		AppDictRules: []config.AppDictRule{
			{
				Class: "Code",
				Dictionary: []config.Replacement{
					{From: "接口", To: "REST API"},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := rules.DictionaryForApp("帮我查一下接口和小遥", "code")
	if got != "帮我查一下REST API和小遥AI" {
		t.Fatalf("DictionaryForApp(code) = %q", got)
	}
	gotOther := rules.DictionaryForApp("帮我查一下接口和小遥", "firefox")
	if gotOther != "帮我查一下API和小遥AI" {
		t.Fatalf("DictionaryForApp(firefox) = %q", gotOther)
	}
}
