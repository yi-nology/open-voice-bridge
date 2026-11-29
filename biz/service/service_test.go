package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/oekit/logx"

	"github.com/yi-nology/open-voice-bridge/internal/asr"
	"github.com/yi-nology/open-voice-bridge/internal/config"
	"github.com/yi-nology/open-voice-bridge/internal/core"
	"github.com/yi-nology/open-voice-bridge/internal/device"
	"github.com/yi-nology/open-voice-bridge/internal/llm"
	"github.com/yi-nology/open-voice-bridge/internal/mcp"
	"github.com/yi-nology/open-voice-bridge/internal/remap"
	"github.com/yi-nology/open-voice-bridge/internal/text"
)

type fakeAgent struct {
	phraseText   string
	seqMu        sync.Mutex
	seqActions   map[int]remap.AgentAction
	rewriteRules []config.AppRewriteRule
	streaming    bool
	wake         bool
	wakeWord     string
	lookback     bool
	lookbackSecs int
	connected    bool
	ready        bool
	engine       asr.Engine
	view         *core.AgentView
	address      string
}

func (f *fakeAgent) Status() core.AgentView {
	if f.view != nil {
		return *f.view
	}
	return core.AgentView{
		Connected:  f.connected,
		Ready:      f.ready,
		LastText:   "你好",
		MicHealthy: true,
	}
}

func (f *fakeAgent) Reconnect() error { return nil }
func (f *fakeAgent) SetLookback(enabled bool, seconds int) {
	f.seqMu.Lock()
	defer f.seqMu.Unlock()
	f.lookback = enabled
	f.lookbackSecs = seconds
}

func (f *fakeAgent) RecoverLookback(seconds int) bool {
	f.seqMu.Lock()
	defer f.seqMu.Unlock()
	return f.lookback
}

func (f *fakeAgent) SetWake(enabled bool, word string) {
	f.seqMu.Lock()
	defer f.seqMu.Unlock()
	f.wake = enabled
	f.wakeWord = word
}

func (f *fakeAgent) WakeStatus() (bool, error) {
	f.seqMu.Lock()
	defer f.seqMu.Unlock()
	return f.wake, nil
}

func (f *fakeAgent) SetStreamingSubtitles(on bool) {
	f.seqMu.Lock()
	defer f.seqMu.Unlock()
	f.streaming = on
}

func (f *fakeAgent) SetRewriteRules(rules []config.AppRewriteRule) {
	f.seqMu.Lock()
	defer f.seqMu.Unlock()
	f.rewriteRules = rules
}

func (f *fakeAgent) SetSeqActions(actions map[int]remap.AgentAction) {
	f.seqMu.Lock()
	defer f.seqMu.Unlock()
	f.seqActions = actions
}

func (f *fakeAgent) InsertPhrase(slot int) (string, bool) {
	if f.phraseText == "" {
		return "", false
	}
	return f.phraseText, true
}
func (f *fakeAgent) SetAddress(address string) error {
	f.address = address
	return nil
}
func (f *fakeAgent) RestartAudio(context.Context) error { return nil }
func (f *fakeAgent) SetEngine(engine asr.Engine)        { f.engine = engine }
func (f *fakeAgent) SetLLM(processor llm.Processor)     {}
func (f *fakeAgent) SetTextRules(rules core.TextRules)  {}
func (f *fakeAgent) ASRName() string {
	if f.engine != nil {
		return f.engine.Name()
	}
	return "fake"
}

type fakeHelper struct {
	mu         sync.Mutex
	status     *core.HelperResponse
	applied    map[string]string
	devices    []device.Match
	allowPower bool
	applyErr   error
	callErr    error
}

func (f *fakeHelper) powerPolicy() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.allowPower
}

func (f *fakeHelper) appliedSnapshot() map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.applied
}

func (f *fakeHelper) devicesSnapshot() []device.Match {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.devices
}

func (f *fakeHelper) Call(ctx context.Context, payload core.HelperRequest) (core.HelperResponse, error) {
	if f.callErr != nil {
		return core.HelperResponse{}, f.callErr
	}
	if payload.Cmd == "apply" && f.applyErr != nil {
		return core.HelperResponse{}, f.applyErr
	}
	if payload.Cmd == "apply" {
		f.mu.Lock()
		f.applied = payload.Mapping
		f.mu.Unlock()
		return core.HelperResponse{OK: true, Config: "{}"}, nil
	}
	if payload.Cmd == "set_devices" {
		f.mu.Lock()
		f.devices = payload.Devices
		f.allowPower = payload.AllowPower
		n := len(f.devices)
		f.mu.Unlock()
		return core.HelperResponse{OK: true, Devices: n}, nil
	}
	if f.status != nil {
		return *f.status, nil
	}
	return core.HelperResponse{
		KeydActive:    true,
		RemotePresent: true,
		Mapping:       map[string]string{"power": "esc"},
		Config:        "{}",
	}, nil
}

// testOps wires the real builders so tests exercise the production paths.
func testOps() Ops {
	return Ops{
		BuildASR:        asr.Build,
		BuildLLM:        llm.Build,
		BuildRules:      func(c config.TextConfig) (core.TextRules, error) { return text.New(c) },
		ValidateASR:     asr.Validate,
		DiagnoseASR:     asr.Diagnose,
		DiagnoseLLM:     llm.Diagnose,
		Connect:         func(context.Context, string) error { return nil },
		Disconnect:      func(context.Context, string) error { return nil },
		MergeDefaults:   remap.MergeDefaults,
		ValidateMapping: remap.Validate,
		RewriteActions:  remap.RewriteAgentActions,
		Devices:         device.Builtin(),
		AppendAudit:     func(core.AuditEntry) error { return nil },
		Tokens:          mcp.NewStore(""),
	}
}

func newTestService(t *testing.T) (*Service, *fakeAgent, *fakeHelper, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := config.Default()
	agent := &fakeAgent{connected: true, ready: true}
	helper := &fakeHelper{}
	svc := New(cfg, path, agent, helper, nil, logx.NewSlogLogger("service-test"), testOps())
	return svc, agent, helper, path
}

func TestApplySavesCustomProfile(t *testing.T) {
	svc, _, _, path := newTestService(t)
	if _, err := svc.Apply(context.Background(), map[string]string{"power": "esc", "f5": "f24"}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Keymap.Profile != "custom" {
		t.Fatalf("profile = %q", loaded.Keymap.Profile)
	}
	if loaded.Keymap.Profiles["custom"]["power"] != "esc" {
		t.Fatalf("custom = %+v", loaded.Keymap.Profiles["custom"])
	}
}

func TestSaveAndDeleteProfile(t *testing.T) {
	svc, _, _, path := newTestService(t)
	mapping := config.DefaultProfiles()["minimal"]
	if _, err := svc.SaveKeymapProfile(context.Background(), "studio", mapping); err != nil {
		t.Fatalf("SaveKeymapProfile: %v", err)
	}
	profile, profiles := svc.KeymapProfiles(context.Background())
	if profile != "studio" || profiles["studio"] == nil {
		t.Fatalf("profiles = %v %v", profile, profiles)
	}
	if err := svc.DeleteKeymapProfile(context.Background(), "coding"); err == nil {
		t.Fatal("built-in profile deletion should fail")
	}
	if _, err := svc.ApplyKeymapProfile(context.Background(), "coding"); err != nil {
		t.Fatalf("ApplyKeymapProfile: %v", err)
	}
	if err := svc.DeleteKeymapProfile(context.Background(), "studio"); err != nil {
		t.Fatalf("DeleteKeymapProfile: %v", err)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if _, ok := loaded.Keymap.Profiles["studio"]; ok {
		t.Fatalf("studio still present: %+v", loaded.Keymap.Profiles)
	}
}

func TestSyncKeymapAppliesConfiguredProfile(t *testing.T) {
	svc, _, helper, _ := newTestService(t)
	svc.SyncKeymap(context.Background())
	applied := helper.appliedSnapshot()
	if applied == nil || applied["power"] != "esc" {
		t.Fatalf("applied = %+v", applied)
	}
}

func TestDevicesAndSelection(t *testing.T) {
	svc, agent, helper, path := newTestService(t)
	if err := svc.SaveDevice(context.Background(), config.DeviceConfig{
		ID:      "rc003-2",
		Name:    "Second",
		Address: "AA:BB:CC:DD:EE:01",
		Profile: "rc003",
		Enabled: true,
	}); err != nil {
		t.Fatalf("SaveDevice: %v", err)
	}
	if err := svc.SaveDevice(context.Background(), config.DeviceConfig{
		ID:      "generic-1",
		Name:    "Generic",
		Address: "AA:BB:CC:DD:EE:02",
		Profile: "generic-ble-hid",
		Enabled: true,
		Vendor:  "1234",
		Product: "5678",
	}); err != nil {
		t.Fatalf("SaveDevice generic: %v", err)
	}
	if err := svc.SelectDevice(context.Background(), "rc003-2"); err != nil {
		t.Fatalf("SelectDevice: %v", err)
	}
	if agent.address != "AA:BB:CC:DD:EE:01" {
		t.Fatalf("agent address = %q", agent.address)
	}
	svc.SyncDevices(context.Background())
	devices := helper.devicesSnapshot()
	if len(devices) != 3 {
		t.Fatalf("matchers = %+v", devices)
	}
	if devices[2].Vendor != "1234" || devices[2].Product != "5678" {
		t.Fatalf("generic matcher = %+v", devices[2])
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.ActiveDevice != "rc003-2" {
		t.Fatalf("active = %q", loaded.ActiveDevice)
	}
	if err := svc.DeleteDevice(context.Background(), "rc003-2"); err == nil {
		t.Fatal("deleting active device should fail")
	}
}

func TestLLMConfigService(t *testing.T) {
	svc, _, _, path := newTestService(t)
	data := svc.LLMConfig(context.Background())
	if !data.OK {
		t.Fatalf("llm config = %+v", data)
	}
	if presets := data.Presets; len(presets) < 3 {
		t.Fatalf("presets = %+v", presets)
	}
	next := config.LLMConfig{Enabled: false, Provider: "minimax", Mode: "cleanup", TimeoutSeconds: 20}
	if err := svc.UpdateLLMConfig(context.Background(), next); err != nil {
		t.Fatalf("UpdateLLMConfig: %v", err)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.LLM.Provider != "minimax" {
		t.Fatalf("llm = %+v", loaded.LLM)
	}
	diagnostics := svc.TestLLM(context.Background(), "minimax", false)
	if len(diagnostics) == 0 {
		t.Fatal("no llm diagnostics")
	}
}

func TestSaveLLMKey(t *testing.T) {
	svc, _, _, path := newTestService(t)
	// The UI flow saves the config first. Without a configured key path
	// SaveLLMKey falls back to ~/.config/xiaoyao/llm.key (next test) — this
	// test used to clobber the developer's real key file.
	keyFile := filepath.Join(t.TempDir(), "llm.key")
	next := config.LLMConfig{Enabled: false, Provider: "custom", Mode: "cleanup", TimeoutSeconds: 20, APIKeyFile: keyFile}
	if err := svc.UpdateLLMConfig(context.Background(), next); err != nil {
		t.Fatalf("UpdateLLMConfig: %v", err)
	}
	if err := svc.SaveLLMKey(context.Background(), "sk-test\n"); err != nil {
		t.Fatalf("SaveLLMKey: %v", err)
	}
	info, err := os.Stat(keyFile)
	if err != nil {
		t.Fatalf("stat key: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("key perm = %o", info.Mode().Perm())
	}
	data, err := os.ReadFile(keyFile)
	if err != nil || string(data) != "sk-test\n" {
		t.Fatalf("key = %q err=%v", data, err)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.LLM.APIKeyFile != keyFile {
		t.Fatalf("api key path = %q, want %q", loaded.LLM.APIKeyFile, keyFile)
	}
}

func TestSaveLLMKeyDefaultPathStaysUnderHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	svc, _, _, path := newTestService(t)
	if err := svc.SaveLLMKey(context.Background(), "sk-test\n"); err != nil {
		t.Fatalf("SaveLLMKey: %v", err)
	}
	want := filepath.Join(home, ".config", "xiaoyao", "llm.key")
	data, err := os.ReadFile(want)
	if err != nil || string(data) != "sk-test\n" {
		t.Fatalf("key at %s = %q err=%v", want, data, err)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.LLM.APIKeyFile != want {
		t.Fatalf("api key path = %q, want %q", loaded.LLM.APIKeyFile, want)
	}
}

func TestLLMLiveDiagnostic(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}]}`))
	}))
	defer server.Close()
	svc, _, _, _ := newTestService(t)
	svc.cfgMu.Lock()
	svc.cfg.LLM = config.LLMConfig{Enabled: true, Provider: "custom", BaseURL: server.URL, Model: "test", Mode: "cleanup", TimeoutSeconds: 5}
	svc.cfgMu.Unlock()
	diagnostics := svc.TestLLM(context.Background(), "", true)
	found := false
	for _, diagnostic := range diagnostics {
		if strings.HasPrefix(diagnostic.Detail, "live:") {
			found = true
		}
	}
	if !found {
		t.Fatalf("diagnostics = %+v", diagnostics)
	}
}

func TestTextConfigService(t *testing.T) {
	svc, _, _, path := newTestService(t)
	next := config.TextConfig{
		Dictionary: []config.Replacement{{From: "米授权", To: "MiniMax"}},
		Snippets:   []config.Snippet{{Trigger: "收货地址", Text: "北京市海淀区"}},
	}
	if err := svc.UpdateTextConfig(context.Background(), next); err != nil {
		t.Fatalf("UpdateTextConfig: %v", err)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(loaded.Text.Dictionary) != 1 || len(loaded.Text.Snippets) != 1 {
		t.Fatalf("text = %+v", loaded.Text)
	}
	data := svc.TextConfig(context.Background())
	if !data.OK {
		t.Fatalf("text config = %+v", data)
	}
}

// OPS-01: phone input has been configurable only by editing the file before
// boot. The UI switch must persist through the same validated Save as every
// other setting and ask for a restart (the listener starts with the service).
func TestSetPhoneEnabledPersistsConfig(t *testing.T) {
	svc, _, _, path := newTestService(t)
	if err := svc.SetPhoneEnabled(true); err != nil {
		t.Fatalf("SetPhoneEnabled(true): %v", err)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !loaded.Phone.Enabled {
		t.Fatal("phone.enabled = false after enabling")
	}
	if err := svc.SetPhoneEnabled(false); err != nil {
		t.Fatalf("SetPhoneEnabled(false): %v", err)
	}
	loaded, err = config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Phone.Enabled {
		t.Fatal("phone.enabled = true after disabling")
	}
}

// The write goes through config.Save, so an invalid phone section cannot be
// switched on (SEC-03/DOM-08) and a failed save must not leave the in-memory
// flag flipped.
func TestSetPhoneEnabledRejectsInvalidPhoneSection(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	svc.cfgMu.Lock()
	svc.cfg.Phone.TLS = "off"
	svc.cfg.Phone.Addr = "0.0.0.0:8788"
	svc.cfgMu.Unlock()
	if err := svc.SetPhoneEnabled(true); err == nil {
		t.Fatal("SetPhoneEnabled accepted non-loopback plaintext phone config")
	}
	svc.cfgMu.RLock()
	enabled := svc.cfg.Phone.Enabled
	svc.cfgMu.RUnlock()
	if enabled {
		t.Fatal("in-memory flag flipped despite the failed save")
	}
}

// ARC-12: the helper refuses KEY_POWER until the agent pushes the policy, so
// SyncDevices must carry phone.allow_power_key — in both directions, because a
// stale true would outlive the user's decision to turn it off.
func TestSyncDevicesCarriesThePowerKeyPolicy(t *testing.T) {
	svc, _, helper, _ := newTestService(t)
	svc.SyncDevices(context.Background())
	if helper.powerPolicy() {
		t.Fatal("a default config pushed the power policy as enabled")
	}
	svc.cfgMu.Lock()
	svc.cfg.Phone.AllowPowerKey = true
	svc.cfgMu.Unlock()
	svc.SyncDevices(context.Background())
	if !helper.powerPolicy() {
		t.Fatal("the opt-in never reached the helper")
	}
	svc.cfgMu.Lock()
	svc.cfg.Phone.AllowPowerKey = false
	svc.cfgMu.Unlock()
	svc.SyncDevices(context.Background())
	if helper.powerPolicy() {
		t.Fatal("withdrawing the opt-in left the helper enabled")
	}
}

// S2: the picker path pastes the phrase bound to a slot and reports the text
// so the overlay can confirm the insert.
func TestPastePhraseForwardsToAgent(t *testing.T) {
	svc, agent, _, _ := newTestService(t)
	agent.phraseText = "收货地址：北京市海淀区"
	text, ok := svc.PastePhrase(3)
	if !ok || text != "收货地址：北京市海淀区" {
		t.Fatalf("PastePhrase = %q,%v", text, ok)
	}
	if _, ok := svc.PastePhrase(1); !ok {
		t.Fatal("second pick dropped")
	}
	agent.phraseText = ""
	if _, ok := svc.PastePhrase(1); ok {
		t.Fatal("empty slot reported as pasted")
	}
}

// S3: applying a mapping rewrites type()/open() seq steps into agent(n) keys
// for the daemon and registers what each slot means with the agent.
func TestApplyRewritesDeferredSeqSteps(t *testing.T) {
	svc, agent, helper, _ := newTestService(t)
	_, err := svc.Apply(context.Background(), map[string]string{
		"f5": `seq(open(firefox), 120, type(你好))`,
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	applied := helper.appliedSnapshot()
	if applied["f5"] != "seq(agent(0), 120, agent(1))" {
		t.Fatalf("helper got %q", applied["f5"])
	}
	agent.seqMu.Lock()
	defer agent.seqMu.Unlock()
	if len(agent.seqActions) != 2 || agent.seqActions[0].Kind != "open" || agent.seqActions[1].Arg != "你好" {
		t.Fatalf("registry = %+v", agent.seqActions)
	}
}

// S5: app-aware rewrite rules validate modes, persist, and reach the live
// pipeline; the typed LLM config save must not wipe them.
func TestUpdateLLMAppRulesValidatesAndPersists(t *testing.T) {
	svc, agent, _, path := newTestService(t)
	if err := svc.UpdateLLMAppRules([]config.AppRewriteRule{
		{Class: "mail", Mode: "cleanup"},
		{Class: "code", Mode: "off"},
	}); err != nil {
		t.Fatalf("UpdateLLMAppRules: %v", err)
	}
	agent.seqMu.Lock()
	got := agent.rewriteRules
	agent.seqMu.Unlock()
	if len(got) != 2 || got[1].Mode != "off" {
		t.Fatalf("agent rules = %+v", got)
	}
	if err := svc.UpdateLLMAppRules([]config.AppRewriteRule{{Class: "mail", Mode: "nonsense"}}); err == nil {
		t.Fatal("unknown mode accepted")
	}
	if err := svc.UpdateLLMAppRules([]config.AppRewriteRule{{Class: "", Mode: "off"}}); err == nil {
		t.Fatal("empty class accepted")
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.LLM.AppRules) != 2 {
		t.Fatalf("persisted rules = %+v", loaded.LLM.AppRules)
	}
}

// S6: the streaming toggle persists and reaches the live agent.
func TestSetStreamingSubtitlesPersistsAndApplies(t *testing.T) {
	svc, agent, _, path := newTestService(t)
	if err := svc.SetStreamingSubtitles(true); err != nil {
		t.Fatalf("SetStreamingSubtitles: %v", err)
	}
	agent.seqMu.Lock()
	on := agent.streaming
	agent.seqMu.Unlock()
	if !on {
		t.Fatal("agent did not receive the toggle")
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.StreamingSubtitles {
		t.Fatal("toggle not persisted")
	}
	if !svc.StreamingSubtitles() {
		t.Fatal("getter disagrees")
	}
}
