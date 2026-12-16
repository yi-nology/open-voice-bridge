package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"github.com/yi-nology/open-voice-bridge/internal/config"
	"github.com/yi-nology/open-voice-bridge/internal/core"
)

func freefallEngine(deps Deps) *server.Hertz {
	s := New(deps)
	h := server.New()
	h.Use(s.Security)
	h.GET("/api/freefall", s.FreefallState)
	h.POST("/api/freefall/config", s.FreefallConfigSave)
	h.POST("/api/freefall/send", s.FreefallSend)
	h.POST("/api/freefall/stop", s.FreefallStop)
	h.POST("/api/freefall/clear", s.FreefallClear)
	h.POST("/api/freefall/overlay", s.FreefallOverlay)
	h.POST("/api/freefall/check", s.FreefallCheck)
	return h
}

func TestAdminFreefallEndpoints(t *testing.T) {
	st := core.FreefallStateView{
		Enabled:        true,
		Running:        false,
		Binary:         "freefall",
		Mode:           "sandbox",
		TimeoutSeconds: 120,
		Overlay:        true,
		CommandPrefix:  "小遥助手",
	}
	var lastSent string
	var overlayVal bool
	var stopped, cleared bool

	h := freefallEngine(Deps{
		FreefallState: func() core.FreefallStateView { return st },
		FreefallSave: func(next config.FreefallConfig) error {
			st.Enabled = next.Enabled
			st.Binary = next.Binary
			st.Mode = next.Mode
			st.CommandPrefix = next.CommandPrefix
			st.TimeoutSeconds = next.TimeoutSeconds
			st.Overlay = next.OverlayEnabled()
			return nil
		},
		FreefallSend: func(_ context.Context, text string) error {
			lastSent = text
			st.Running = true
			return nil
		},
		FreefallStop: func(_ context.Context) error {
			stopped = true
			st.Running = false
			return nil
		},
		FreefallClear: func(_ context.Context) error {
			cleared = true
			st.LastReply = ""
			return nil
		},
		FreefallOverlay: func(_ context.Context, visible bool) error {
			overlayVal = visible
			return nil
		},
		FreefallCheck: func() core.FreefallCheckView {
			return core.FreefallCheckView{OK: true, Binary: st.Binary, BinaryOK: true, RTCOK: true, AuthOK: true}
		},
	})

	sameOrigin := []ut.Header{
		{Key: "Origin", Value: "http://127.0.0.1:8787"},
		{Key: "Sec-Fetch-Site", Value: "same-origin"},
	}

	// GET /api/freefall
	resp := ut.PerformRequest(h.Engine, "GET", "http://127.0.0.1:8787/api/freefall", nil)
	if resp.Code != consts.StatusOK {
		t.Fatalf("GET /api/freefall = %d %s", resp.Code, resp.Body.String())
	}

	// POST /api/freefall/config
	cfgBody := `{"enabled":true,"binary":"/opt/bin/freefall","mode":"sandbox","timeout_seconds":60,"overlay":false,"command_prefix":"小遥助手"}`
	resp = ut.PerformRequest(h.Engine, "POST", "http://127.0.0.1:8787/api/freefall/config",
		&ut.Body{Body: bytes.NewBufferString(cfgBody), Len: len(cfgBody)}, sameOrigin...)
	if resp.Code != consts.StatusOK || st.Binary != "/opt/bin/freefall" || st.Overlay {
		t.Fatalf("POST /api/freefall/config = %d %s (state=%+v)", resp.Code, resp.Body.String(), st)
	}

	// POST /api/freefall/send
	sendBody := `{"text":"打开浏览器"}`
	resp = ut.PerformRequest(h.Engine, "POST", "http://127.0.0.1:8787/api/freefall/send",
		&ut.Body{Body: bytes.NewBufferString(sendBody), Len: len(sendBody)}, sameOrigin...)
	if resp.Code != consts.StatusOK || lastSent != "打开浏览器" {
		t.Fatalf("POST /api/freefall/send = %d %s (lastSent=%q)", resp.Code, resp.Body.String(), lastSent)
	}

	// POST /api/freefall/clear
	resp = ut.PerformRequest(h.Engine, "POST", "http://127.0.0.1:8787/api/freefall/clear",
		&ut.Body{Body: bytes.NewBufferString(`{}`), Len: 2}, sameOrigin...)
	if resp.Code != consts.StatusOK || !cleared {
		t.Fatalf("POST /api/freefall/clear = %d %s", resp.Code, resp.Body.String())
	}

	// POST /api/freefall/overlay
	ovBody := `{"visible":true}`
	resp = ut.PerformRequest(h.Engine, "POST", "http://127.0.0.1:8787/api/freefall/overlay",
		&ut.Body{Body: bytes.NewBufferString(ovBody), Len: len(ovBody)}, sameOrigin...)
	if resp.Code != consts.StatusOK || !overlayVal {
		t.Fatalf("POST /api/freefall/overlay = %d %s", resp.Code, resp.Body.String())
	}

	// POST /api/freefall/stop
	resp = ut.PerformRequest(h.Engine, "POST", "http://127.0.0.1:8787/api/freefall/stop",
		&ut.Body{Body: bytes.NewBufferString(`{}`), Len: 2}, sameOrigin...)
	if resp.Code != consts.StatusOK || !stopped {
		t.Fatalf("POST /api/freefall/stop = %d %s", resp.Code, resp.Body.String())
	}

	// POST /api/freefall/check
	resp = ut.PerformRequest(h.Engine, "POST", "http://127.0.0.1:8787/api/freefall/check",
		&ut.Body{Body: bytes.NewBufferString(`{}`), Len: 2}, sameOrigin...)
	if resp.Code != consts.StatusOK {
		t.Fatalf("POST /api/freefall/check = %d %s", resp.Code, resp.Body.String())
	}
	var checkView core.FreefallCheckView
	if err := json.Unmarshal(resp.Body.Bytes(), &checkView); err != nil || !checkView.OK {
		t.Fatalf("check response = %s (err=%v)", resp.Body.String(), err)
	}
}

func TestAdminFreefallUnavailableWhenNil(t *testing.T) {
	h := freefallEngine(Deps{})
	sameOrigin := []ut.Header{
		{Key: "Origin", Value: "http://127.0.0.1:8787"},
		{Key: "Sec-Fetch-Site", Value: "same-origin"},
	}
	resp := ut.PerformRequest(h.Engine, "GET", "http://127.0.0.1:8787/api/freefall", nil)
	if resp.Code != consts.StatusServiceUnavailable {
		t.Fatalf("GET /api/freefall nil = %d, want 503", resp.Code)
	}
	resp = ut.PerformRequest(h.Engine, "POST", "http://127.0.0.1:8787/api/freefall/send",
		&ut.Body{Body: bytes.NewBufferString(`{"text":"hi"}`), Len: 12}, sameOrigin...)
	if resp.Code != consts.StatusServiceUnavailable {
		t.Fatalf("POST /api/freefall/send nil = %d, want 503", resp.Code)
	}
}
