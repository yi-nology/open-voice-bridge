// Package agent coordinates BLE, ATVV audio, ASR and text injection.
package agent

import (
	"context"
	"fmt"
	"github.com/yi-nology/open-voice-bridge/internal/speech"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	oeerrors "github.com/oekit/pkg/errors"

	"github.com/oekit/concurrency/async"
	"github.com/oekit/logx"
	"github.com/oekit/pkg/contextx"

	"github.com/yi-nology/open-voice-bridge/internal/asr"
	"github.com/yi-nology/open-voice-bridge/internal/atvv"
	"github.com/yi-nology/open-voice-bridge/internal/audio"
	"github.com/yi-nology/open-voice-bridge/internal/config"
	"github.com/yi-nology/open-voice-bridge/internal/core"
	"github.com/yi-nology/open-voice-bridge/internal/gtvkeys"
	"github.com/yi-nology/open-voice-bridge/internal/input"
	"github.com/yi-nology/open-voice-bridge/internal/keys"
	"github.com/yi-nology/open-voice-bridge/internal/llm"
	"github.com/yi-nology/open-voice-bridge/internal/miccap"
	"github.com/yi-nology/open-voice-bridge/internal/paste"
	"github.com/yi-nology/open-voice-bridge/internal/redact"
	"github.com/yi-nology/open-voice-bridge/internal/remap"
)

var log = logx.Delegating("agent")

type Agent struct {
	cfg     config.Config
	asr     asr.Engine
	asrMu   sync.RWMutex
	llm     llm.Processor
	llmMu   sync.RWMutex // guards llm, llmAppRules and fgClass (the LLM face)
	text    core.TextRules
	textMu  sync.RWMutex
	audio   audio.Sink
	audioMu sync.Mutex
	watcher keys.F24Watcher

	seqMu      sync.RWMutex
	seqActions map[int]remap.AgentAction

	llmAppRules []config.AppRewriteRule
	fgClass     func() (string, error)

	streaming   atomic.Bool
	partialMu   sync.Mutex
	partialStop context.CancelFunc

	gattMu      sync.Mutex
	gattKeys    func(gtvkeys.Event)
	gattDecoder *gtvkeys.Decoder

	wakeMu     sync.Mutex
	wakeStop   context.CancelFunc
	wakeSource miccap.FrameSource
	wakeWord   string
	wakeOn     bool
	wakeErr    error
	lookbackOn atomic.Bool
	ring       *sampleRing

	hub *input.Hub

	mu          sync.Mutex
	addrMu      sync.RWMutex
	address     string
	transport   Transport
	session     Session
	connected   bool
	ready       bool
	lastText    string
	lastAt      time.Time
	lastLatency time.Duration

	linkFactory TransportFactory
	linkStart   time.Duration
	linkCeiling time.Duration

	dictMu        sync.Mutex
	dictation     []int16
	dictTruncated bool // the open capture hit its time cap (DOM-09)
	maxSample     int

	// ATVV keepalive & frame-stall watchdog state (GetSayAll/ATVVoice parity).
	kaMu         sync.Mutex
	kaStop       chan struct{}
	kaClosed     bool
	kaLastFrame  time.Time
	micStreaming bool
	onMicState   func(state string)
	condMu       sync.Mutex
	cond         *atvv.AudioConditioner

	pipeline *speech.Pipeline
	speechQ  serialQueue

	reconnectCh chan struct{}
	transcripts chan speech.Transcript

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	closeOnce sync.Once
	closeErr  error
}

// speech.Transcript is one finalized utterance emitted for live subtitles.

func New(cfg config.Config, engine asr.Engine, sink audio.Sink) *Agent {
	a := &Agent{
		cfg:         cfg,
		address:     cfg.Address,
		asr:         engine,
		audio:       sink,
		watcher:     keys.NewF24Watcher(),
		reconnectCh: make(chan struct{}, 1),
		transcripts: make(chan speech.Transcript, 16),
		maxSample:   core.Cap(cfg.MaxUtterance),
		linkFactory: DefaultTransportFactory,
		linkStart:   time.Second,
		linkCeiling: 30 * time.Second,
	}
	a.pipeline = a.newPipeline()
	return a
}

// SetTransportFactory swaps the link factory; call it before Start to run
// connectLoop against fakes instead of a radio (ARC-08).
func (a *Agent) SetTransportFactory(f TransportFactory) {
	a.linkFactory = f
}

// newPipeline wires the shared transcription chain to the agent's live
// collaborators so provider/rule/LLM switches apply without rebuilding it.
func (a *Agent) newPipeline() *speech.Pipeline {
	return speech.New(speech.Options{
		Engine: func() asr.Engine {
			a.asrMu.RLock()
			defer a.asrMu.RUnlock()
			return a.asr
		},
		Rules: func() core.TextRules {
			a.textMu.RLock()
			defer a.textMu.RUnlock()
			return a.text
		},
		Processor: func() llm.Processor {
			a.llmMu.RLock()
			defer a.llmMu.RUnlock()
			return a.llm
		},
		PasteEnabled: func() bool { return a.cfg.PasteEnabled },
		PasteText:    paste.Injector(a.cfg.PasteBackend),
		SendKeys:     paste.Key,
		RewriteMode:  a.rewriteModeFor,
		ActiveClass:  a.activeClassFor,
		Sink:         a.recordTranscript,
		ASRTimeout:   180 * time.Second,
	})
}

// Speech exposes the shared transcription chain so another input source (the
// phone listener) can run an utterance through exactly the same path as the
// BLE remote: same engine, same rules, same subtitle and history sink.
func (a *Agent) Speech() *speech.Pipeline { return a.pipeline }

// SetActiveClassFunc injects the foreground-window probe the app-aware
// rewrite rules (S5) and per-app dictionary rules match against.
func (a *Agent) SetActiveClassFunc(f func() (string, error)) {
	a.llmMu.Lock()
	defer a.llmMu.Unlock()
	a.fgClass = f
}

func (a *Agent) activeClassFor() (string, error) {
	a.llmMu.RLock()
	f := a.fgClass
	a.llmMu.RUnlock()
	if f == nil {
		return "", nil
	}
	return f()
}

// SetRewriteRules installs the app-aware rewrite rules (S5).
func (a *Agent) SetRewriteRules(rules []config.AppRewriteRule) {
	a.llmMu.Lock()
	defer a.llmMu.Unlock()
	a.llmAppRules = rules
}

// rewriteModeFor resolves the mode for the current foreground app: the first
// matching rule wins, "" means the global configured mode.
func (a *Agent) rewriteModeFor() string {
	a.llmMu.RLock()
	rules := a.llmAppRules
	probe := a.fgClass
	a.llmMu.RUnlock()
	if len(rules) == 0 {
		return ""
	}
	class := ""
	if probe != nil {
		if value, err := probe(); err == nil {
			class = value
		}
	}
	for _, rule := range rules {
		if core.MatchWindowClass(class, rule.Class) {
			return rule.Mode
		}
	}
	return ""
}

// SetStreamingSubtitles toggles live partial recognition (S6).
func (a *Agent) SetStreamingSubtitles(on bool) { a.streaming.Store(on) }

// SetFreefall wires optional voice-prefix routing to an external Freefall CLI
// manager (colonelpanic8/freefall --interactive).
func (a *Agent) SetFreefall(
	cfg func() (enabled bool, prefix string),
	match func(text, prefix string) (action, arg string, matched bool),
	handle func(context.Context, string, string) error,
) {
	a.pipeline.SetFreefall(cfg, match, handle)
}

// startPartialLoop begins throttled partial recognition of the capture in
// flight (S6). Each tick copies the freshest window of the buffer so the
// capture path is never disturbed (DOM-02), and at most one partial ASR call
// runs at a time.
func (a *Agent) startPartialLoop() {
	a.stopPartialLoop()
	if !a.streaming.Load() {
		return
	}
	a.mu.Lock()
	parent := a.ctx
	a.mu.Unlock()
	if parent == nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	a.partialMu.Lock()
	a.partialStop = cancel
	a.partialMu.Unlock()
	async.GoSafe(func() { a.partialLoop(ctx) })
}

func (a *Agent) stopPartialLoop() {
	a.partialMu.Lock()
	if a.partialStop != nil {
		a.partialStop()
		a.partialStop = nil
	}
	a.partialMu.Unlock()
}

// partialSnapshot copies the freshest PartialSamples of the capture in
// flight. The draft line only previews the last seconds of speech; copying
// the whole capture re-uploaded the same audio once per tick (O(n²) over the
// wire) and allocated the full buffer every 1.2s.
func (a *Agent) partialSnapshot(rate int) []int16 {
	a.dictMu.Lock()
	defer a.dictMu.Unlock()
	budget := core.PartialSamples(rate)
	start := 0
	if len(a.dictation) > budget {
		start = len(a.dictation) - budget
	}
	return append([]int16(nil), a.dictation[start:]...)
}

func (a *Agent) partialLoop(ctx context.Context) {
	ticker := time.NewTicker(1200 * time.Millisecond)
	defer ticker.Stop()
	var inflight atomic.Bool
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !a.streaming.Load() {
				continue
			}
			rate := a.currentSampleRate()
			snapshot := a.partialSnapshot(rate)
			// Wait for half a second of speech so short taps stay single-call.
			if len(snapshot) < 2*core.MinUtterance(rate) {
				continue
			}
			if !inflight.CompareAndSwap(false, true) {
				continue
			}
			utterance := speech.Utterance{Samples: snapshot, SampleRate: rate, Ref: speech.SourceRef{Kind: "remote"}}
			async.GoSafe(func() {
				defer inflight.Store(false)
				if ctx.Err() != nil {
					return
				}
				text, err := a.pipeline.TranscribePartial(ctx, utterance)
				if err != nil || text == "" {
					return
				}
				a.recordTranscript(speech.Transcript{Text: text, Source: "remote", Partial: true, At: time.Now()})
			})
		}
	}
}

// InsertPhrase pastes the phrase bound to slot n via the shared pipeline —
// the UI picker path beside the phrase1..phrase8 key actions.
func (a *Agent) InsertPhrase(slot int) (string, bool) {
	return a.pipeline.InsertPhrase(slot)
}

// recordTranscript updates the agent's last-result fields and forwards the
// utterance to the subtitle stream.
func (a *Agent) recordTranscript(transcript speech.Transcript) {
	if transcript.Command != "" || transcript.Partial {
		// Voice commands and partials are not dictation: they stay out of the
		// "last text" strip even though the subtitle stream still sees them.
		// Same non-blocking publish as dictation — a full stream (or a reader
		// that exited) must never hang the pipeline sink (P2-1).
		a.publishTranscript(transcript)
		return
	}
	a.mu.Lock()
	a.lastText = transcript.Text
	a.lastAt = transcript.At
	a.lastLatency = transcript.Latency
	a.mu.Unlock()
	a.publishTranscript(transcript)
}

// Transcripts yields finalized utterances for the subtitle stream.
func (a *Agent) Transcripts() <-chan speech.Transcript { return a.transcripts }

// SetGattKeyHandler installs the sink for decoded GATT button reports (the
// Google TV family's key channel). It is safe to leave unset: the reports are
// then decoded and dropped.
func (a *Agent) SetGattKeyHandler(fn func(gtvkeys.Event)) {
	a.gattMu.Lock()
	defer a.gattMu.Unlock()
	a.gattKeys = fn
}

// handleKeyReport decodes one raw HID report and forwards the transitions.
func (a *Agent) handleKeyReport(source string, data []byte) {
	a.gattMu.Lock()
	decoder, handler := a.gattDecoder, a.gattKeys
	a.gattMu.Unlock()
	if decoder == nil || handler == nil {
		return
	}
	for _, event := range decoder.Handle(source, data) {
		handler(event)
	}
}

// SetHub registers the BLE remote as an input source. It is safe to leave the
// hub unset; the agent behaves exactly as before when no hub is provided.
func (a *Agent) SetHub(hub *input.Hub) {
	a.mu.Lock()
	a.hub = hub
	a.mu.Unlock()
	// Register outside the lock: the hub calls back into Status (DOM-14).
	if hub != nil {
		hub.Register(remoteSource{a})
	}
}

// audioActive reports whether the remote is capturing dictation samples now.
func (a *Agent) audioActive() bool {
	a.dictMu.Lock()
	defer a.dictMu.Unlock()
	return len(a.dictation) > 0
}

// currentHub reads the input hub under the agent lock (DOM-14).
func (a *Agent) currentHub() *input.Hub {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.hub
}

// acquireMic claims the microphone for BLE dictation. The remote preempts: a
// phone that started first must not cost the RC003 an utterance.
func (a *Agent) acquireMic() {
	hub := a.currentHub()
	if hub == nil {
		return
	}
	hub.AcquireAudioForce(input.RemoteID)
}

// releaseMic frees the microphone when the capture closes, before ASR runs: the
// agent-side FIFO is what orders the transcriptions now (the pipeline itself
// takes no pipeline-wide lock), so holding the claim across recognition would
// keep phones at "busy" for the whole recognition window and buy nothing.
func (a *Agent) releaseMic() {
	hub := a.currentHub()
	if hub == nil {
		return
	}
	hub.ReleaseAudio(input.RemoteID)
}

func (a *Agent) publishTranscript(transcript speech.Transcript) {
	select {
	case a.transcripts <- transcript:
	default:
		log.Debug("transcript stream full; dropping subtitle line")
	}
}

func (a *Agent) Start(parent context.Context) error {
	a.ctx, a.cancel = context.WithCancel(parent)
	if err := a.watcher.Start(a.ctx); err != nil {
		return oeerrors.Wrap(err, "start voice-key watcher")
	}
	a.wg.Add(2)
	async.GoSafe(func() {
		defer a.wg.Done()
		a.watchF24()
	})
	async.GoSafe(func() {
		defer a.wg.Done()
		a.connectLoop()
	})
	return nil
}

func (a *Agent) Close(ctx context.Context) error {
	a.stopPartialLoop()
	a.stopAudioKeepAliveAndMarkClosed()
	a.closeOnce.Do(func() {
		if a.cancel != nil {
			a.cancel()
		}
		var failures []error
		if a.watcher != nil {
			failures = append(failures, a.watcher.Close(ctx))
		}
		a.mu.Lock()
		transport := a.transport
		a.mu.Unlock()
		if transport != nil {
			failures = append(failures, transport.Close(ctx))
		}
		a.audioMu.Lock()
		sink := a.audio
		a.audioMu.Unlock()
		if sink != nil {
			failures = append(failures, sink.Close(ctx))
		}
		a.asrMu.RLock()
		engine := a.asr
		a.asrMu.RUnlock()
		if engine != nil {
			failures = append(failures, engine.Close(ctx))
		}
		a.llmMu.RLock()
		processor := a.llm
		a.llmMu.RUnlock()
		if processor != nil {
			failures = append(failures, processor.Close(ctx))
		}
		a.wg.Wait()
		a.closeErr = joinAgentErrors(failures)
	})
	return a.closeErr
}

func joinAgentErrors(errs []error) error {
	var out error
	for _, err := range errs {
		out = oeerrors.Append(out, err)
	}
	return out
}

func (a *Agent) SetTextRules(rules core.TextRules) {
	a.textMu.Lock()
	a.text = rules
	a.textMu.Unlock()
}

func (a *Agent) SetLLM(processor llm.Processor) {
	a.llmMu.Lock()
	old := a.llm
	a.llm = processor
	a.llmMu.Unlock()
	if old != nil {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := old.Close(closeCtx); err != nil {
			log.Warn("close previous LLM processor", "err", err)
		}
		cancel()
	}
	if processor != nil {
		log.Info("LLM post-processor switched", "name", processor.Name())
	}
}

func (a *Agent) SetEngine(engine asr.Engine) {
	a.asrMu.Lock()
	old := a.asr
	a.asr = engine
	a.asrMu.Unlock()
	if old != nil {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := old.Close(closeCtx); err != nil {
			log.Warn("close previous ASR engine", "err", err)
		}
		cancel()
	}
	if engine != nil {
		log.Info("ASR provider switched", "chain", engine.Name())
	}
}

func (a *Agent) watchF24() {
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-a.watcher.C():
			a.micOpen()
		}
	}
}

func (a *Agent) micOpen() {
	_ = a.MicOpen()
}

// MicOpen sends ATVV MIC_OPEN over the active BLE link (used by HID voice key
// and the optional Linux session D-Bus control service org.xiaoyao.Bridge1).
func (a *Agent) MicOpen() error {
	a.mu.Lock()
	session := a.session
	transport := a.transport
	a.mu.Unlock()
	if session == nil || transport == nil || session.Caps() == nil {
		return oeerrors.New("ATVV remote not ready")
	}
	log.Info("HID/D-Bus voice key -> MIC_OPEN")
	cmd := session.MicOpenCommand()
	async.GoSafe(func() {
		if err := transport.WriteTX(cmd); err != nil {
			log.Warn("MIC_OPEN failed", "err", err)
		}
	})
	return nil
}

// MicClose sends ATVV MIC_CLOSE and drains any open capture window.
func (a *Agent) MicClose() error {
	a.mu.Lock()
	session := a.session
	transport := a.transport
	a.mu.Unlock()
	if session == nil || transport == nil {
		return oeerrors.New("ATVV remote not connected")
	}
	a.stopAudioKeepAlive()
	if s, ok := session.(*atvv.Session); ok {
		s.CloseMic()
	}
	a.setMicStreaming(false)
	a.releaseMic()
	a.closeCapture()
	if s, ok := session.(*atvv.Session); ok {
		if err := transport.WriteTX(s.MicCloseCommand()); err != nil {
			return oeerrors.Wrap(err, "MIC_CLOSE")
		}
	}
	return nil
}

// MicToggle toggles the remote microphone, returning the resulting state label.
func (a *Agent) MicToggle() string {
	if a.MicState() == "streaming" {
		_ = a.MicClose()
		return "closing"
	}
	if err := a.MicOpen(); err != nil {
		return a.MicState()
	}
	return "opening"
}

// MicState returns one of "disconnected", "connected", "streaming" (matching
// GetSayAll/ATVVoice's D-Bus State property).
func (a *Agent) MicState() string {
	a.mu.Lock()
	connected := a.connected
	a.mu.Unlock()
	if !connected {
		return "disconnected"
	}
	a.kaMu.Lock()
	streaming := a.micStreaming
	a.kaMu.Unlock()
	if streaming {
		return "streaming"
	}
	return "connected"
}

// OnMicStateChange installs a callback fired on ATVV mic state transitions.
func (a *Agent) OnMicStateChange(fn func(state string)) {
	a.kaMu.Lock()
	a.onMicState = fn
	a.kaMu.Unlock()
}

func (a *Agent) setMicStreaming(streaming bool) {
	a.kaMu.Lock()
	if a.micStreaming == streaming {
		a.kaMu.Unlock()
		return
	}
	a.micStreaming = streaming
	cb := a.onMicState
	a.kaMu.Unlock()
	if cb != nil {
		cb(a.MicState())
	}
}

func (a *Agent) startAudioKeepAlive() {
	kaSec := a.cfg.ATVV.KeepAliveSeconds
	ftSec := a.cfg.ATVV.FrameTimeoutSeconds
	a.kaMu.Lock()
	if a.kaStop != nil {
		close(a.kaStop)
		a.kaStop = nil
	}
	if a.kaClosed || (kaSec <= 0 && ftSec <= 0) {
		a.kaMu.Unlock()
		return
	}
	stop := make(chan struct{})
	a.kaStop = stop
	a.kaLastFrame = time.Now()
	a.kaMu.Unlock()

	var kaTicker *time.Ticker
	var kaCh <-chan time.Time
	if kaSec > 0 {
		kaTicker = time.NewTicker(time.Duration(kaSec) * time.Second)
		kaCh = kaTicker.C
	}
	var ftTicker *time.Ticker
	var ftCh <-chan time.Time
	if ftSec > 0 {
		ftTicker = time.NewTicker(time.Second)
		ftCh = ftTicker.C
	}
	async.GoSafe(func() {
		if kaTicker != nil {
			defer kaTicker.Stop()
		}
		if ftTicker != nil {
			defer ftTicker.Stop()
		}
		ftDur := time.Duration(ftSec) * time.Second
		for {
			select {
			case <-a.ctx.Done():
				return
			case <-stop:
				return
			case <-kaCh:
				a.kaMu.Lock()
				stillActive := a.kaStop == stop
				a.kaMu.Unlock()
				if !stillActive {
					return
				}
				a.mu.Lock()
				sess := a.session
				tr := a.transport
				a.mu.Unlock()
				if tr == nil || sess == nil {
					continue
				}
				if s, ok := sess.(*atvv.Session); ok {
					if cmd := s.KeepAliveCommand(); len(cmd) > 0 {
						if err := tr.WriteTX(cmd); err != nil {
							log.Debug("ATVV keepalive failed", "err", err)
						}
					}
				}
			case <-ftCh:
				a.kaMu.Lock()
				if a.kaStop != stop {
					a.kaMu.Unlock()
					return
				}
				idle := time.Since(a.kaLastFrame)
				timedOut := idle >= ftDur
				if timedOut {
					a.kaStop = nil
				}
				a.kaMu.Unlock()
				if timedOut {
					log.Warn("ATVV audio frame timeout; closing capture", "idle", idle.Round(time.Second))
					a.mu.Lock()
					sess := a.session
					a.mu.Unlock()
					if s, ok := sess.(*atvv.Session); ok {
						s.CloseMic()
					}
					a.releaseMic()
					a.closeCapture()
					a.setMicStreaming(false)
					return
				}
			}
		}
	})
}

func (a *Agent) touchAudioFrame() {
	a.kaMu.Lock()
	a.kaLastFrame = time.Now()
	a.kaMu.Unlock()
}

func (a *Agent) stopAudioKeepAlive() {
	a.kaMu.Lock()
	stop := a.kaStop
	a.kaStop = nil
	a.kaMu.Unlock()
	if stop != nil {
		close(stop)
	}
}

func (a *Agent) stopAudioKeepAliveAndMarkClosed() {
	a.kaMu.Lock()
	a.kaClosed = true
	stop := a.kaStop
	a.kaStop = nil
	a.kaMu.Unlock()
	if stop != nil {
		close(stop)
	}
}

func (a *Agent) connectLoop() {
	backoff := linkBackoff{start: a.linkStart, ceiling: a.linkCeiling}
	backoff.reset()
	for {
		if a.ctx.Err() != nil {
			return
		}
		transport, session, err := a.linkFactory(a.currentAddress())
		if err != nil {
			log.Warn("BLE link open failed", "err", err, "retry_in", backoff.current())
			if !backoff.wait(a.ctx) {
				return
			}
			continue
		}
		if err := transport.Connect(a.ctx); err != nil {
			log.Warn("BLE connect failed", "err", err, "retry_in", backoff.current())
			if !backoff.wait(a.ctx) {
				return
			}
			continue
		}
		a.mu.Lock()
		a.transport = transport
		a.session = session
		a.connected = true
		a.ready = false
		a.mu.Unlock()
		if err := transport.Subscribe(a.handleAudio, a.handleControl); err != nil {
			log.Warn("ATVV subscribe failed", "err", err, "retry_in", backoff.current())
			a.dropLink(transport)
			if !backoff.wait(a.ctx) {
				return
			}
			continue
		}
		// The key channel is optional (KeySubscribable): the Google TV family
		// reports buttons over GATT because its HID descriptor never reaches
		// the kernel input stack. A fresh decoder per connection keeps held
		// state from leaking across reconnects.
		if subscribable, ok := transport.(KeySubscribable); ok {
			decoder := gtvkeys.NewDecoder()
			a.gattMu.Lock()
			a.gattDecoder = decoder
			a.gattMu.Unlock()
			if err := subscribable.SubscribeKeys(a.handleKeyReport); err != nil {
				log.Debug("HID report channel unavailable", "err", err)
			}
		}
		if err := transport.WriteTX(atvv.GetCapabilities); err != nil {
			log.Warn("GET_CAPABILITIES failed", "err", err, "retry_in", backoff.current())
			a.dropLink(transport)
			if !backoff.wait(a.ctx) {
				return
			}
			continue
		}
		log.Info("ATVV bridge ready", "address", redact.MAC(a.cfg.Address))
		backoff.reset()
		select {
		case <-a.ctx.Done():
			a.dropLink(transport)
			return
		case <-transport.Disconnected():
			log.Warn("BLE disconnected")
		case <-a.reconnectCh:
			log.Info("BLE reconnect requested")
		}
		a.dropLink(transport)
		if !core.Sleep(a.ctx, 2*time.Second) {
			return
		}
	}
}

// dropLink closes the transport and clears the connected state. The close
// failure is logged, never fatal — the next loop iteration reconnects.
func (a *Agent) dropLink(transport Transport) {
	if err := transport.Close(a.ctx); err != nil {
		log.Warn("close transport", "err", err)
	}
	a.markDisconnected()
}

func (a *Agent) currentAddress() string {
	a.addrMu.RLock()
	defer a.addrMu.RUnlock()
	return a.address
}

// SetAddress switches the active Bluetooth device and reconnects.
func (a *Agent) SetAddress(address string) error {
	address = strings.TrimSpace(address)
	if address == "" {
		return oeerrors.New("device address is empty")
	}
	a.addrMu.Lock()
	a.address = address
	a.addrMu.Unlock()
	log.Info("BLE address switched", "address", redact.MAC(address))
	return a.Reconnect()
}

func (a *Agent) markDisconnected() {
	a.stopPartialLoop()
	a.stopAudioKeepAlive()
	// A capture cut short by a disconnect never reaches the audio-stop path, but
	// the samples in hand are words the user already spoke, so they are
	// transcribed before the claim drops (I5). During shutdown the request would
	// paste into a desktop that is going away, so the buffer is simply lost.
	if a.ctx == nil || a.ctx.Err() == nil {
		a.closeCapture()
	}
	// The claim has to go here either way, or phones would find the microphone
	// busy forever.
	a.releaseMic()
	a.mu.Lock()
	a.connected = false
	a.ready = false
	a.transport = nil
	a.session = nil
	a.mu.Unlock()
	a.kaMu.Lock()
	wasStreaming := a.micStreaming
	a.micStreaming = false
	cb := a.onMicState
	a.kaMu.Unlock()
	if cb != nil && wasStreaming {
		cb("disconnected")
	}
}

func (a *Agent) handleControl(data []byte) {
	a.mu.Lock()
	session := a.session
	transport := a.transport
	a.mu.Unlock()
	if session == nil {
		return
	}
	switch session.HandleControl(data) {
	case atvv.EventCaps:
		caps := session.Caps()
		if caps != nil {
			log.Info("ATVV caps",
				"version", fmt.Sprintf("0x%04x", caps.Version),
				"codec", fmt.Sprintf("0x%02x", caps.Codecs),
				"frame", caps.FrameSize,
				"rate", caps.SampleRate,
			)
			if caps.SampleRate != core.SampleRate {
				// The decoder is rate-agnostic, but cloud providers are not:
				// an 8 kHz remote will be refused by MiMo instead of being
				// silently transcribed as sped-up speech (DOM-01).
				log.Warn("remote negotiated a non-16 kHz codec", "rate", caps.SampleRate)
			}
		}
		a.mu.Lock()
		a.ready = true
		a.mu.Unlock()
		a.kaMu.Lock()
		alreadyStreaming := a.micStreaming
		cb := a.onMicState
		a.kaMu.Unlock()
		if !alreadyStreaming && cb != nil {
			cb("connected")
		}
	case atvv.EventMicButton:
		log.Info("ATVV mic button -> MIC_OPEN")
		if transport != nil {
			async.GoSafe(func() {
				if err := transport.WriteTX(session.MicOpenCommand()); err != nil {
					log.Warn("MIC_OPEN failed", "err", err)
				}
			})
		}
	case atvv.EventAudioStart:
		log.Info("audio stream started")
		a.acquireMic()
		a.resetDictation()
		a.condMu.Lock()
		a.cond = atvv.NewAudioConditioner(a.cfg.ATVV.GainDB, a.cfg.ATVV.LowpassHz, session.SampleRate())
		a.condMu.Unlock()
		a.startPartialLoop()
		a.startAudioKeepAlive()
		a.setMicStreaming(true)
	case atvv.EventAudioStartDup:
		// The device started a new capture without our seeing an audio-stop, so
		// the buffered samples belong to the previous sentence. Drain them here
		// and keep the microphone claim, or the two would merge into one
		// utterance (DOM-03).
		log.Info("duplicate audio start -> closing the open capture")
		a.closeCapture()
		a.resetDictation()
		a.condMu.Lock()
		a.cond.Reset()
		a.condMu.Unlock()
		a.touchAudioFrame()
	case atvv.EventAudioStop:
		log.Info("audio stream stopped")
		a.stopAudioKeepAlive()
		a.setMicStreaming(false)
		a.releaseMic()
		a.closeCapture()
	}
}

func (a *Agent) handleAudio(data []byte) {
	a.mu.Lock()
	session := a.session
	a.mu.Unlock()
	if session == nil {
		return
	}
	samples := session.HandleAudio(data)
	if len(samples) == 0 {
		return
	}
	a.touchAudioFrame()
	if a.cfg.ATVV.GainDB > 0 || a.cfg.ATVV.LowpassHz > 0 {
		a.condMu.Lock()
		if a.cond == nil {
			a.cond = atvv.NewAudioConditioner(a.cfg.ATVV.GainDB, a.cfg.ATVV.LowpassHz, session.SampleRate())
		}
		cond := a.cond
		a.condMu.Unlock()
		samples = cond.Process(samples)
	}
	a.audioMu.Lock()
	sink := a.audio
	a.audioMu.Unlock()
	if sink != nil {
		if err := sink.Write(samples); err != nil {
			log.Warn("virtual mic write failed", "err", err)
		}
	}
	a.dictMu.Lock()
	room := a.maxSample - len(a.dictation)
	if room > 0 {
		if room > len(samples) {
			room = len(samples)
		}
		a.dictation = append(a.dictation, samples[:room]...)
	}
	if room < len(samples) {
		// The capture ran into its time cap (DOM-09): label it, same as the
		// phone's too_long path.
		a.dictTruncated = true
	}
	a.dictMu.Unlock()
}

// resetDictation opens a fresh capture. It must not reuse the previous backing
// array: that array may still be on its way to the ASR request (DOM-02). The
// fresh array is sized for the capture budget — growing from nil re-allocated
// the whole dictation repeatedly (5.7MB/26 allocs for 30s against one alloc
// when the budget is known).
func (a *Agent) resetDictation() {
	a.dictMu.Lock()
	a.dictation = make([]int16, 0, a.maxSample)
	a.dictTruncated = false
	a.dictMu.Unlock()
}

// takeDictation drains the current capture and returns sole ownership of its
// samples together with the truncation flag.
func (a *Agent) takeDictation() ([]int16, bool) {
	a.dictMu.Lock()
	defer a.dictMu.Unlock()
	samples := a.dictation
	truncated := a.dictTruncated
	a.dictation = nil
	a.dictTruncated = false
	return samples, truncated
}

// submitSpeech queues one transcription task on the agent-side FIFO. A full
// backlog drops the utterance with a warning that carries its length, never
// its content (SEC-02).
func (a *Agent) submitSpeech(source string, seconds int, task func()) {
	if a.speechQ.offer(task) {
		return
	}
	log.Warn("transcription backlog full; dropping an utterance", "source", source, "seconds", seconds)
}

// closeCapture ends the capture that is open now. Draining happens on the
// dispatch goroutine, before any later audio-start can touch the buffer, and
// only the request runs in the background (I2) — through the bounded FIFO, so
// a burst of sentences stays ordered and in-flight work stays capped (SEC-08).
func (a *Agent) closeCapture() {
	a.stopPartialLoop()
	samples, truncated := a.takeDictation()
	if len(samples) == 0 {
		return
	}
	rate := a.currentSampleRate()
	a.submitSpeech("remote", len(samples)/max(rate, 1), func() { a.runSpeech(samples, rate, truncated) })
}

// finalize drains and transcribes inline; it is the synchronous form used when
// the caller must observe the result before returning.
func (a *Agent) finalize() {
	samples, truncated := a.takeDictation()
	a.runSpeech(samples, a.currentSampleRate(), truncated)
}

func (a *Agent) runSpeech(samples []int16, rate int, truncated bool) {
	ctx := contextx.OrBackground(a.ctx)
	a.pipeline.Transcribe(ctx, speech.Utterance{
		Samples:    samples,
		SampleRate: rate,
		Ref: speech.SourceRef{
			Kind:    string(input.KindRemote),
			Name:    a.cfg.DeviceName(),
			Address: a.currentAddress(),
		},
		Truncated: truncated,
	})
}

// currentSampleRate reports the rate the remote negotiated, defaulting to
// 16 kHz before caps arrive.
func (a *Agent) currentSampleRate() int {
	a.mu.Lock()
	session := a.session
	a.mu.Unlock()
	if session == nil {
		return core.SampleRate
	}
	return session.SampleRate()
}

func (a *Agent) Reconnect() error {
	select {
	case a.reconnectCh <- struct{}{}:
	default:
	}
	return nil
}

func (a *Agent) RestartAudio(ctx context.Context) error {
	a.audioMu.Lock()
	old := a.audio
	a.audioMu.Unlock()
	if old != nil {
		if err := old.Close(ctx); err != nil {
			log.Warn("close previous audio sink", "err", err)
		}
	}
	sink, err := audio.New(audio.Config{
		SinkName:   a.cfg.SinkName,
		SourceName: a.cfg.SourceName,
	})
	if err != nil {
		return err
	}
	// The sink's processes and watchdog live on the agent's lifetime context,
	// not on this request's (CON-05): a restarted sink must survive the HTTP
	// call that asked for it.
	lifeCtx := contextx.OrBackground(a.ctx)
	if err := sink.Start(lifeCtx); err != nil {
		return err
	}
	a.audioMu.Lock()
	a.audio = sink
	a.audioMu.Unlock()
	return a.Reconnect()
}

func (a *Agent) Status() core.AgentView {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asrMu.RLock()
	engine := a.asr
	a.asrMu.RUnlock()
	view := core.AgentView{
		Connected:   a.connected,
		Ready:       a.ready,
		LastText:    a.lastText,
		LastAt:      a.lastAt,
		MicHealthy:  a.micHealthyLocked(),
		LastLatency: a.lastLatency,
		ASR:         "unknown",
	}
	if engine != nil {
		view.ASR = engine.Name()
		view.ASRLocal = engine.Local()
	}
	return view
}

func (a *Agent) micHealthyLocked() bool {
	a.audioMu.Lock()
	sink := a.audio
	a.audioMu.Unlock()
	return sink != nil && sink.Healthy()
}

func (a *Agent) ASRName() string {
	a.asrMu.RLock()
	defer a.asrMu.RUnlock()
	if a.asr == nil {
		return "unknown"
	}
	return a.asr.Name()
}
