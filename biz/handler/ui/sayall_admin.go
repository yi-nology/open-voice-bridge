package ui

import (
	"context"
	"mime"
	"regexp"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
)

var sayallFilenameSanitizer = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// SayAllPresets returns the built-in 10-key presets (Codex, Claude Code, Chrome,
// WeChat, CapCut, media, WPS, full-keyboard).
func (s *Server) SayAllPresets(_ context.Context, c *app.RequestContext) {
	if s.deps.SayAllPresets == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "presets unavailable"})
		return
	}
	c.JSON(consts.StatusOK, sayallPresetsReply{OK: true, Presets: s.deps.SayAllPresets()})
}

// ImportSayAllProfile imports a portable `.sayall` (sayall-transfer 1.0) JSON
// package and activates the converted keymap profile.
func (s *Server) ImportSayAllProfile(ctx context.Context, c *app.RequestContext) {
	if s.deps.ImportSayAllProfile == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "sayall import unavailable"})
		return
	}
	body := c.Request.Body()
	if len(body) == 0 || len(body) > 512*1024 {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: "invalid .sayall payload"})
		return
	}
	res, err := s.deps.ImportSayAllProfile(ctx, body)
	if err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	c.JSON(consts.StatusOK, res)
}

// ExportSayAllProfile exports the active (or requested) keymap profile in
// `sayall-transfer 1.0` `.sayall` format.
func (s *Server) ExportSayAllProfile(_ context.Context, c *app.RequestContext) {
	if s.deps.ExportSayAllProfile == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "sayall export unavailable"})
		return
	}
	profileID := string(c.Query("profile"))
	resolvedID, data, err := s.deps.ExportSayAllProfile(profileID)
	if err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	safeName := sayallFilenameSanitizer.ReplaceAllString(resolvedID, "-")
	if safeName == "" {
		safeName = "profile"
	}
	c.Response.Header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{
		"filename": safeName + ".sayall",
	}))
	c.Data(consts.StatusOK, "application/json; charset=utf-8", data)
}
