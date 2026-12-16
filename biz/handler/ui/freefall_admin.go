package ui

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"github.com/yi-nology/open-voice-bridge/internal/config"
	"github.com/yi-nology/open-voice-bridge/internal/core"
)

type freefallConfigReq struct {
	Enabled        bool   `json:"enabled"`
	Binary         string `json:"binary"`
	Mode           string `json:"mode"`
	Context        string `json:"context"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	PlayAudio      bool   `json:"play_audio"`
	Overlay        *bool  `json:"overlay,omitempty"`
	CommandPrefix  string `json:"command_prefix"`
}

type freefallSendReq struct {
	Text   string `json:"text"`
	Action string `json:"action,omitempty"`
}

type freefallOverlayReq struct {
	Visible bool `json:"visible"`
}

type freefallActionReply struct {
	OK    bool                   `json:"ok"`
	Error string                 `json:"error,omitempty"`
	State core.FreefallStateView `json:"state"`
}

// FreefallState returns the current Freefall CLI bridge config and live session state.
func (s *Server) FreefallState(_ context.Context, c *app.RequestContext) {
	if s.deps.FreefallState == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "freefall unavailable"})
		return
	}
	c.JSON(consts.StatusOK, s.deps.FreefallState())
}

// FreefallConfigSave persists and hot-applies the Freefall CLI bridge settings.
func (s *Server) FreefallConfigSave(_ context.Context, c *app.RequestContext) {
	if s.deps.FreefallSave == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "freefall unavailable"})
		return
	}
	var req freefallConfigReq
	if err := json.Unmarshal(c.Request.Body(), &req); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	cfg := config.FreefallConfig{
		Enabled:        req.Enabled,
		Binary:         req.Binary,
		Mode:           req.Mode,
		Context:        req.Context,
		TimeoutSeconds: req.TimeoutSeconds,
		PlayAudio:      req.PlayAudio,
		Overlay:        req.Overlay,
		CommandPrefix:  req.CommandPrefix,
	}
	if err := s.deps.FreefallSave(cfg); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	var state core.FreefallStateView
	if s.deps.FreefallState != nil {
		state = s.deps.FreefallState()
	}
	c.JSON(consts.StatusOK, freefallActionReply{OK: true, State: state})
}

// FreefallSend submits a text instruction (or explicit start action) to Freefall.
func (s *Server) FreefallSend(ctx context.Context, c *app.RequestContext) {
	if s.deps.FreefallSend == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "freefall unavailable"})
		return
	}
	var req freefallSendReq
	if err := json.Unmarshal(c.Request.Body(), &req); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	var err error
	if strings.EqualFold(strings.TrimSpace(req.Action), "start") {
		if s.deps.FreefallStart == nil {
			c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "freefall unavailable"})
			return
		}
		err = s.deps.FreefallStart(ctx, "")
	} else {
		err = s.deps.FreefallSend(ctx, req.Text)
	}
	if err != nil {
		c.JSON(consts.StatusBadRequest, freefallActionReply{OK: false, Error: err.Error(), State: s.freefallState()})
		return
	}
	c.JSON(consts.StatusOK, freefallActionReply{OK: true, State: s.freefallState()})
}

// FreefallStop ends any active Freefall CLI session cleanly.
func (s *Server) FreefallStop(ctx context.Context, c *app.RequestContext) {
	if s.deps.FreefallStop == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "freefall unavailable"})
		return
	}
	if err := s.deps.FreefallStop(ctx); err != nil {
		c.JSON(consts.StatusBadRequest, freefallActionReply{OK: false, Error: err.Error(), State: s.freefallState()})
		return
	}
	c.JSON(consts.StatusOK, freefallActionReply{OK: true, State: s.freefallState()})
}

// FreefallClear clears Freefall's desktop ink overlay via /clear.
func (s *Server) FreefallClear(ctx context.Context, c *app.RequestContext) {
	if s.deps.FreefallClear == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "freefall unavailable"})
		return
	}
	if err := s.deps.FreefallClear(ctx); err != nil {
		c.JSON(consts.StatusBadRequest, freefallActionReply{OK: false, Error: err.Error(), State: s.freefallState()})
		return
	}
	c.JSON(consts.StatusOK, freefallActionReply{OK: true, State: s.freefallState()})
}

// FreefallOverlay toggles Freefall's desktop ink overlay via /overlay on|off.
func (s *Server) FreefallOverlay(ctx context.Context, c *app.RequestContext) {
	if s.deps.FreefallOverlay == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "freefall unavailable"})
		return
	}
	var req freefallOverlayReq
	if err := json.Unmarshal(c.Request.Body(), &req); err != nil {
		c.JSON(consts.StatusBadRequest, reply{OK: false, Error: err.Error()})
		return
	}
	if err := s.deps.FreefallOverlay(ctx, req.Visible); err != nil {
		c.JSON(consts.StatusBadRequest, freefallActionReply{OK: false, Error: err.Error(), State: s.freefallState()})
		return
	}
	c.JSON(consts.StatusOK, freefallActionReply{OK: true, State: s.freefallState()})
}

// FreefallCheck probes the host for freefall binaries and Codex auth presence.
func (s *Server) FreefallCheck(_ context.Context, c *app.RequestContext) {
	if s.deps.FreefallCheck == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{OK: false, Error: "freefall unavailable"})
		return
	}
	c.JSON(consts.StatusOK, s.deps.FreefallCheck())
}

func (s *Server) freefallState() core.FreefallStateView {
	if s.deps.FreefallState == nil {
		return core.FreefallStateView{}
	}
	return s.deps.FreefallState()
}
