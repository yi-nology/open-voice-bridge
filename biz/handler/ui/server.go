// Package ui serves the embedded UI, SSE events, and capture state.
package ui

import (
	"context"
	"io/fs"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/oekit/concurrency/async"
	ekithsse "github.com/oekit/hertz/sse"
	"github.com/oekit/logx"

	"github.com/yi-nology/open-voice-bridge/edge/netguard"
	"github.com/yi-nology/open-voice-bridge/internal/asr"
	"github.com/yi-nology/open-voice-bridge/internal/config"
	"github.com/yi-nology/open-voice-bridge/internal/core"
	"github.com/yi-nology/open-voice-bridge/internal/helper"
	"github.com/yi-nology/open-voice-bridge/internal/history"
	"github.com/yi-nology/open-voice-bridge/internal/llm"
	"github.com/yi-nology/open-voice-bridge/internal/mcp"
	"github.com/yi-nology/open-voice-bridge/internal/phone"
	"github.com/yi-nology/open-voice-bridge/web"
)

var log = logx.Delegating("ui")

type Deps struct {
	Status                func(context.Context) core.StatusView
	Apply                 func(context.Context, map[string]string) (core.HelperResponse, error)
	Reconnect             func(context.Context) error
	RestartMic            func(context.Context) error
	SwitchASR             func(context.Context, string) error
	KeymapProfiles        func(context.Context) (string, map[string]map[string]string)
	ApplyKeymapProfile    func(context.Context, string) (core.HelperResponse, error)
	SaveKeymapProfile     func(context.Context, string, map[string]string) (core.HelperResponse, error)
	DeleteKeymapProfile   func(context.Context, string) error
	SayAllPresets         func() []config.SayAllPreset
	ImportSayAllProfile   func(context.Context, []byte) (core.HelperResponse, error)
	ExportSayAllProfile   func(string) (string, []byte, error)
	ASRConfig             func(context.Context) config.ASRConfigView
	UpdateASRConfig       func(context.Context, config.ASRConfig) error
	TestASR               func(context.Context, string) []asr.Diagnostic
	LLMConfig             func(context.Context) config.LLMConfigView
	UpdateLLMConfig       func(context.Context, config.LLMConfig) error
	TestLLM               func(context.Context, string, bool) []llm.Diagnostic
	SaveLLMKey            func(context.Context, string) error
	History               func(context.Context) []history.Entry
	DeleteHistory         func(context.Context, string) error
	ClearHistory          func(context.Context) error
	Stats                 func() history.UsageStats
	TextConfig            func(context.Context) config.TextConfigView
	UpdateTextConfig      func(context.Context, config.TextConfig) error
	Devices               func(context.Context) core.DevicesView
	DiscoverDevices       func(context.Context) core.DiscoveredView
	SelectDevice          func(context.Context, string) error
	SetDeviceEnabled      func(context.Context, string, bool) error
	SaveDevice            func(context.Context, config.DeviceConfig) error
	DeleteDevice          func(context.Context, string) error
	ConnectDevice         func(context.Context, string, bool) error
	Ready                 func(context.Context) core.ReadyView
	Inputs                func(context.Context) phone.InputsView
	SnapshotState         func() core.ListeningState
	ExportConfig          func() ([]byte, error)
	ImportConfig          func([]byte) error
	Diagnostics           func(context.Context) core.DiagnosticsView
	MCPVerify             func(string) (mcp.TokenInfo, bool)
	MCPAudit              func(mcp.TokenInfo, string, int)
	MCPCreateToken        func(label string) (core.MCPTokenView, error)
	MCPListTokens         func() core.MCPTokenListView
	MCPRevokeToken        func(id string) core.MCPTokenRevokedView
	PhonePairing          func(context.Context) phone.PairingView
	PhoneDevices          func(context.Context) phone.DeviceListView
	PhoneRevoke           func(context.Context, string) phone.RevokeView
	SetPhoneEnabled       func(bool) error
	PhonePowerKey         func() bool
	SetPhonePowerKey      func(bool) error
	TextCommands          func() (bool, map[string]string)
	UpdateTextCommands    func(bool, map[string]string) error
	ImportSayAllSnippets  func() (int, error)
	PastePhrase           func(int) (string, bool)
	LLMAppRules           func() []config.AppRewriteRule
	UpdateLLMAppRules     func([]config.AppRewriteRule) error
	StreamingSubtitles    func() bool
	SetStreamingSubtitles func(bool) error
	PasteConfig           func() (bool, string)
	SetPasteConfig        func(bool, string) error
	HistoryPolicy         func() (int, bool)
	SetHistoryPolicy      func(int, bool) error
	Permissions           func(context.Context) core.PermissionsView
	WakeConfig            func() (bool, string)
	SetWake               func(bool, string) error
	LookbackConfig        func() (bool, int)
	SetLookback           func(bool, int) error
	RecoverLookback       func(int) bool
	FreefallState         func() core.FreefallStateView
	FreefallSave          func(config.FreefallConfig) error
	FreefallCheck         func() core.FreefallCheckView
	FreefallStart         func(context.Context, string) error
	FreefallSend          func(context.Context, string) error
	FreefallStop          func(context.Context) error
	FreefallClear         func(context.Context) error
	FreefallOverlay       func(context.Context, bool) error
	FreefallSnapshot      func() core.FreefallSnapshot
	HelperSocket          string
}

type sseClient struct {
	ch      chan any
	dropped int // events lost to a full buffer (I4)
}

// sseGap is the out-of-band "you missed frames" SSE marker.
type sseGap struct {
	Event   string `json:"event"`
	Dropped int    `json:"dropped"`
}

type Server struct {
	deps            Deps
	helper          *helper.Client
	mu              sync.Mutex
	clients         map[*sseClient]struct{}
	capture         *helper.Capture
	captureStarting bool
}

func New(deps Deps) *Server {
	return &Server{
		deps:    deps,
		helper:  helper.New(deps.HelperSocket),
		clients: make(map[*sseClient]struct{}),
	}
}

// AssetsFS exposes the embedded asset tree for the Hertz static handler.
func AssetsFS() fs.FS {
	sub, err := fs.Sub(web.FS, "assets")
	if err != nil {
		panic("ui: embedded web/assets missing: " + err.Error())
	}
	return sub
}

// Security is the loopback/origin middleware applied to every Hertz route.
func (s *Server) Security(ctx context.Context, c *app.RequestContext) {
	netguard.WriteHeaders(netguard.Admin, func(key, value string) { c.Response.Header.Set(key, value) })
	if strings.HasPrefix(string(c.Request.URI().Path()), "/api/") {
		c.Response.Header.Set("Cache-Control", "no-store")
	}
	host := string(c.Request.Host())
	origin := string(c.Request.Header.Peek("Origin"))
	site := string(c.Request.Header.Peek("Sec-Fetch-Site"))
	if !netguard.IsLoopback(host) || !netguard.SameOrigin(string(c.Method()), host, origin, site) {
		c.AbortWithStatus(consts.StatusForbidden)
		return
	}
	c.Next(ctx)
}

// Stats returns the cumulative usage statistics ("使用统计"): lifetime totals
// and per-day numbers. Only counts and durations — never speech content.
func (s *Server) Stats(ctx context.Context, c *app.RequestContext) {
	if s.deps.Stats == nil {
		c.JSON(consts.StatusServiceUnavailable, reply{Error: "stats unavailable"})
		return
	}
	c.JSON(consts.StatusOK, history.StatsView{OK: true, UsageStats: s.deps.Stats()})
}

// UIAsset serves one embedded UI asset (ui.css / ui.js) beside the page.
func (s *Server) UIAsset(name, contentType string) app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		data, err := web.FS.ReadFile(name)
		if err != nil {
			c.NotFound()
			return
		}
		c.Response.Header.Set("Cache-Control", "no-store")
		c.Data(consts.StatusOK, contentType, data)
	}
}

func (s *Server) Root(ctx context.Context, c *app.RequestContext) {
	if string(c.Request.URI().Path()) != "/" {
		c.NotFound()
		return
	}
	data, err := web.FS.ReadFile("ui.html")
	if err != nil {
		c.String(consts.StatusInternalServerError, "ui not found")
		return
	}
	c.Response.Header.Set("Cache-Control", "no-store")
	c.Data(consts.StatusOK, "text/html; charset=utf-8", data)
}

func (s *Server) Events(ctx context.Context, c *app.RequestContext) {
	client := &sseClient{ch: make(chan any, 16)}
	snapshot := s.registerClient(client)
	defer func() {
		s.mu.Lock()
		delete(s.clients, client)
		s.mu.Unlock()
	}()

	stream := ekithsse.NewStream(c)
	defer func() {
		if err := stream.Close(); err != nil {
			log.Debug("close sse stream", "err", err)
		}
	}()
	if err := stream.WriteComment("hello"); err != nil {
		return
	}
	// I4: the first real frame is a state snapshot, so a fresh or returning
	// page cannot be out of sync with the listening pill and capture UI.
	if err := stream.Send("", snapshot); err != nil {
		return
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case event := <-client.ch:
			if err := stream.Send("", event); err != nil {
				return
			}
		case <-ticker.C:
			if err := stream.KeepAlive(); err != nil {
				return
			}
		}
	}
}

// registerClient adds a subscriber and returns the snapshot it must receive
// first (I4).
func (s *Server) registerClient(client *sseClient) core.SnapshotEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clients[client] = struct{}{}
	snap := core.SnapshotEvent{
		Event:     "snapshot",
		Capturing: s.capture != nil,
	}
	if s.deps.SnapshotState != nil {
		state := s.deps.SnapshotState()
		snap.Listening = &state
	}
	if s.deps.FreefallSnapshot != nil {
		ff := s.deps.FreefallSnapshot()
		snap.Freefall = &ff
	}
	return snap
}

// enqueue pushes without blocking. When the buffer is full it drops the
// oldest event so the newest survive, and reports how many were dropped (I4).
func enqueue(ch chan any, event any) int {
	dropped := 0
	for {
		select {
		case ch <- event:
			return dropped
		default:
		}
		select {
		case <-ch:
			dropped++
		default:
			// A concurrent reader emptied the buffer between the selects;
			// this event is lost too.
			return dropped + 1
		}
	}
}

func (s *Server) broadcast(event any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for client := range s.clients {
		if lost := enqueue(client.ch, event); lost > 0 {
			client.dropped += lost
			enqueue(client.ch, sseGap{Event: "stream_gap", Dropped: client.dropped})
		}
	}
}

func (s *Server) IsCapturing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.capture != nil
}

func (s *Server) relayCapture(capture *helper.Capture) {
	for event := range capture.Events() {
		s.broadcast(event)
	}
	s.broadcast(core.HelperEvent{Event: "capture_closed"})
	s.mu.Lock()
	if s.capture == capture {
		s.capture = nil
	}
	s.mu.Unlock()
	closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := capture.Close(closeCtx); err != nil {
		log.Debug("close capture relay", "err", err)
	}
}

func (s *Server) startCapture(ctx context.Context) (string, error) {
	s.mu.Lock()
	if s.capture != nil || s.captureStarting {
		s.mu.Unlock()
		return "", errCaptureRunning
	}
	s.captureStarting = true
	s.mu.Unlock()
	// The helper round-trip runs outside s.mu (CON-02): a slow or wedged
	// helper must not freeze broadcast, every SSE client, or shutdown.
	capture, err := s.helper.StartCapture(ctx)
	s.mu.Lock()
	s.captureStarting = false
	if err != nil {
		s.mu.Unlock()
		return "", err
	}
	s.capture = capture
	s.mu.Unlock()
	async.GoSafe(func() { s.relayCapture(capture) })
	return "capture_started", nil
}

func (s *Server) stopCapture() (string, error) {
	s.mu.Lock()
	capture := s.capture
	s.mu.Unlock()
	if capture == nil {
		return "not_capturing", nil
	}
	if err := capture.Stop(); err != nil {
		return "", err
	}
	return "stopping", nil
}

// Publish broadcasts a domain event to all connected SSE clients.
func (s *Server) Publish(event core.SSEEvent) { s.broadcast(event) }
