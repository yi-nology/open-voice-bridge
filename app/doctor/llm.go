package doctor

import (
	"fmt"
	"os"

	"github.com/yi-nology/open-voice-bridge/internal/config"
	"github.com/yi-nology/open-voice-bridge/internal/llm"
)

// llmChecks reports the optional rewrite stage. It is not dictation core — the
// agent continues without post-processing — so a broken llm section is a
// warning carrying the fix, never a failed run.
func llmChecks(cfg config.Config, configPath string) []check {
	if !cfg.LLM.Enabled {
		return []check{ok("llm: post-processing disabled")}
	}
	checks := []check{ok(fmt.Sprintf("llm: %s via %s", cfg.LLM.Model, cfg.LLM.BaseURL))}
	for _, diagnostic := range llm.Diagnose(cfg.LLM) {
		text := "llm: " + diagnostic.Detail
		if diagnostic.OK {
			checks = append(checks, ok(text))
			continue
		}
		checks = append(checks, warn(text, "edit the llm section in "+configPath))
	}
	return append(checks, llmKeyPermCheck(cfg)...)
}

// llmKeyPermCheck adds the warning Diagnostic.OK cannot express: a
// group-readable key is a real warning even though the file exists. The
// missing-file case is already named by the diagnostics above.
func llmKeyPermCheck(cfg config.Config) []check {
	path := expandHome(cfg.LLM.APIKeyFile)
	if path == "" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm()&0o077 == 0 {
		return nil
	}
	return []check{warn("llm API key is readable by group/other", "chmod 600 "+path)}
}
