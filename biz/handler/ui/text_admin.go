package ui

import (
	"context"
	"encoding/json"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
)

// TextCommands returns the voice-command toggle and map (语音命令). The typed
// text-config model is generated and cannot carry them, so they ride this
// free-form endpoint beside it.
func (s *Server) TextCommands(ctx context.Context, c *app.RequestContext) {
	if s.deps.TextCommands == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "commands unavailable"})
		return
	}
	enabled, commands := s.deps.TextCommands()
	c.JSON(consts.StatusOK, reply{OK: true, Enabled: &enabled, Commands: commands})
}

// TextCommandsSave stores the voice-command toggle and map and applies them
// to the live rules immediately.
func (s *Server) TextCommandsSave(ctx context.Context, c *app.RequestContext) {
	if s.deps.UpdateTextCommands == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "commands unavailable"})
		return
	}
	var req struct {
		Enabled  bool              `json:"enabled"`
		Commands map[string]string `json:"commands"`
	}
	if err := json.Unmarshal(c.Request.Body(), &req); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	if err := s.deps.UpdateTextCommands(req.Enabled, req.Commands); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	c.JSON(consts.StatusOK, reply{OK: true})
}

// PhrasePaste inserts a common phrase into the focused window on request —
// the click path behind the picker overlay.
func (s *Server) PhrasePaste(ctx context.Context, c *app.RequestContext) {
	if s.deps.PastePhrase == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "phrases unavailable"})
		return
	}
	var req struct {
		Slot int `json:"slot"`
	}
	if err := json.Unmarshal(c.Request.Body(), &req); err != nil || req.Slot < 1 {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: "slot required"})
		return
	}
	text, ok := s.deps.PastePhrase(req.Slot)
	if !ok {
		c.JSON(consts.StatusOK, reply{OK: false, Error: "该槽位没有短语"})
		return
	}
	c.JSON(consts.StatusOK, reply{OK: true, Slot: &req.Slot, Text: text})
}

// ImportSayAllSnippets appends the 12 built-in SayAll AI collaboration phrases
// without clobbering user-authored snippets.
func (s *Server) ImportSayAllSnippets(_ context.Context, c *app.RequestContext) {
	if s.deps.ImportSayAllSnippets == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "snippets unavailable"})
		return
	}
	added, err := s.deps.ImportSayAllSnippets()
	if err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	c.JSON(consts.StatusOK, reply{OK: true, Slot: &added})
}

// StreamingSubtitles returns the live-partial-recognition toggle (S6).
func (s *Server) StreamingSubtitles(ctx context.Context, c *app.RequestContext) {
	if s.deps.StreamingSubtitles == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "streaming unavailable"})
		return
	}
	enabled := s.deps.StreamingSubtitles()
	c.JSON(consts.StatusOK, reply{OK: true, Enabled: &enabled})
}

// StreamingSubtitlesSave stores the streaming toggle and applies it live.
func (s *Server) StreamingSubtitlesSave(ctx context.Context, c *app.RequestContext) {
	if s.deps.SetStreamingSubtitles == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "streaming unavailable"})
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.Unmarshal(c.Request.Body(), &req); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	if err := s.deps.SetStreamingSubtitles(req.Enabled); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	c.JSON(consts.StatusOK, reply{OK: true})
}

// PasteConfig returns the text-injection settings. paste_backend matters on
// Wayland hosts where wtype types the wrong keys (labwc): the transcript is
// right, the characters are not.
func (s *Server) PasteConfig(ctx context.Context, c *app.RequestContext) {
	if s.deps.PasteConfig == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "paste unavailable"})
		return
	}
	enabled, backend := s.deps.PasteConfig()
	c.JSON(consts.StatusOK, reply{OK: true, Enabled: &enabled, Backend: backend})
}

// PasteConfigSave stores the injection settings. The backend is resolved when
// the speech pipeline is built, so a change needs a restart.
func (s *Server) PasteConfigSave(ctx context.Context, c *app.RequestContext) {
	if s.deps.SetPasteConfig == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "paste unavailable"})
		return
	}
	var req struct {
		Enabled bool   `json:"enabled"`
		Backend string `json:"backend"`
	}
	if err := json.Unmarshal(c.Request.Body(), &req); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	if err := s.deps.SetPasteConfig(req.Enabled, req.Backend); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	restart := true
	c.JSON(consts.StatusOK, reply{OK: true, RestartRequired: &restart})
}

// WakeConfig returns the wake-word toggle and word (S7).
func (s *Server) WakeConfig(ctx context.Context, c *app.RequestContext) {
	if s.deps.WakeConfig == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "wake unavailable"})
		return
	}
	enabled, word := s.deps.WakeConfig()
	c.JSON(consts.StatusOK, reply{OK: true, Enabled: &enabled, Word: word})
}

// WakeConfigSave stores the wake-word settings and restarts the listener.
func (s *Server) WakeConfigSave(ctx context.Context, c *app.RequestContext) {
	if s.deps.SetWake == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "wake unavailable"})
		return
	}
	var req struct {
		Enabled bool   `json:"enabled"`
		Word    string `json:"word"`
	}
	if err := json.Unmarshal(c.Request.Body(), &req); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	if err := s.deps.SetWake(req.Enabled, req.Word); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	c.JSON(consts.StatusOK, reply{OK: true})
}

// LookbackConfig returns the 回眸 toggle and window (S8).
func (s *Server) LookbackConfig(ctx context.Context, c *app.RequestContext) {
	if s.deps.LookbackConfig == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "lookback unavailable"})
		return
	}
	enabled, seconds := s.deps.LookbackConfig()
	c.JSON(consts.StatusOK, reply{OK: true, Enabled: &enabled, Seconds: &seconds})
}

// LookbackConfigSave stores the 回眸 settings and applies them live.
func (s *Server) LookbackConfigSave(ctx context.Context, c *app.RequestContext) {
	if s.deps.SetLookback == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "lookback unavailable"})
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
		Seconds int  `json:"seconds"`
	}
	if err := json.Unmarshal(c.Request.Body(), &req); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	if err := s.deps.SetLookback(req.Enabled, req.Seconds); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	c.JSON(consts.StatusOK, reply{OK: true})
}

// LookbackRecover transcribes the last seconds of the 回眸 ring (S8).
func (s *Server) LookbackRecover(ctx context.Context, c *app.RequestContext) {
	if s.deps.RecoverLookback == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "lookback unavailable"})
		return
	}
	var req struct {
		Seconds int `json:"seconds"`
	}
	if err := json.Unmarshal(c.Request.Body(), &req); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	if req.Seconds <= 0 {
		req.Seconds = 30
	}
	if !s.deps.RecoverLookback(req.Seconds) {
		c.JSON(consts.StatusOK, reply{OK: false, Error: "回眸环里还没有可识别的语音"})
		return
	}
	c.JSON(consts.StatusOK, reply{OK: true})
}

// HistoryPolicy returns the history retention window and redaction (波 3).
func (s *Server) HistoryPolicy(ctx context.Context, c *app.RequestContext) {
	if s.deps.HistoryPolicy == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "history policy unavailable"})
		return
	}
	retention, redact := s.deps.HistoryPolicy()
	c.JSON(consts.StatusOK, reply{OK: true, RetentionDays: &retention, RedactAddresses: &redact})
}

// HistoryPolicySave stores the history policy and applies it live.
func (s *Server) HistoryPolicySave(ctx context.Context, c *app.RequestContext) {
	if s.deps.SetHistoryPolicy == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "history policy unavailable"})
		return
	}
	var req struct {
		RetentionDays   int  `json:"retention_days"`
		RedactAddresses bool `json:"redact_addresses"`
	}
	if err := json.Unmarshal(c.Request.Body(), &req); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	if err := s.deps.SetHistoryPolicy(req.RetentionDays, req.RedactAddresses); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	c.JSON(consts.StatusOK, reply{OK: true})
}
