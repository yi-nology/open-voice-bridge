// Package llm provides optional post-processing of recognized dictation text.
package llm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	oeerrors "github.com/oekit/pkg/errors"

	"github.com/yi-nology/open-voice-bridge/internal/config"
	"github.com/yi-nology/open-voice-bridge/internal/core"
)

// ModeProcessor is implemented by processors that can switch rewrite mode
// per call (S5 app-aware rewriting). mode "off" is handled by callers.
type ModeProcessor interface {
	ProcessMode(ctx context.Context, text, mode string) (string, error)
}

type Processor = core.LLMProcessor

func Build(cfg config.LLMConfig) (Processor, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return nil, oeerrors.New("llm base_url is required")
	}
	if strings.TrimSpace(cfg.Model) == "" {
		return nil, oeerrors.New("llm model is required")
	}
	key := ""
	if path := strings.TrimSpace(cfg.APIKeyFile); path != "" {
		data, err := os.ReadFile(expandHome(path))
		if err != nil {
			return nil, oeerrors.Wrap(err, "read llm API key")
		}
		key = strings.TrimSpace(string(data))
		if key == "" {
			return nil, oeerrors.New("llm API key file is empty")
		}
	}
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	return NewOpenAI(OpenAIConfig{
		BaseURL: cfg.BaseURL,
		APIKey:  key,
		Model:   cfg.Model,
		Mode:    cfg.Mode,
		Prompt:  cfg.Prompt,
		Timeout: timeout,
	})
}

type Diagnostic = core.LLMDiagnostic

func Diagnose(cfg config.LLMConfig) []Diagnostic {
	var out []Diagnostic
	if !cfg.Enabled {
		return []Diagnostic{{OK: true, Detail: "LLM post-processing disabled"}}
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		out = append(out, Diagnostic{OK: false, Detail: "base_url is empty"})
	}
	if strings.TrimSpace(cfg.Model) == "" {
		out = append(out, Diagnostic{OK: false, Detail: "model is empty"})
	}
	if path := strings.TrimSpace(cfg.APIKeyFile); path != "" {
		path = expandHome(path)
		info, err := os.Stat(path)
		if err != nil {
			out = append(out, Diagnostic{OK: false, Detail: "API key file: " + err.Error()})
		} else if info.Mode().Perm()&0o077 != 0 {
			out = append(out, Diagnostic{OK: true, Detail: "API key readable by group/other; chmod 600 recommended"})
		} else {
			out = append(out, Diagnostic{OK: true, Detail: "API key: " + path})
		}
	} else {
		out = append(out, Diagnostic{OK: true, Detail: "no API key file (local/unauth endpoint)"})
	}
	if len(out) == 0 {
		out = append(out, Diagnostic{OK: true, Detail: "config looks valid"})
	}
	return out
}

func expandHome(path string) string {
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err == nil {
			return filepath.Join(home, path[2:])
		}
	}
	return path
}
