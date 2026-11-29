package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yi-nology/open-voice-bridge/internal/config"
)

func TestBuildDisabled(t *testing.T) {
	processor, err := Build(config.LLMConfig{Enabled: false})
	if err != nil || processor != nil {
		t.Fatalf("processor=%v err=%v", processor, err)
	}
}

func TestPresets(t *testing.T) {
	for _, id := range []string{"minimax", "volcengine", "openai", "deepseek", "custom"} {
		if _, ok := config.LLMPresetByID(id); !ok {
			t.Fatalf("missing preset %q", id)
		}
	}
}

func TestOpenAIProcess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["model"] != "test-model" {
			t.Fatalf("model = %v", body["model"])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"你好，世界。"}}]}`))
	}))
	defer server.Close()
	keyFile := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(keyFile, []byte("test-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	processor, err := Build(config.LLMConfig{
		Enabled:    true,
		Provider:   "custom",
		BaseURL:    server.URL + "/v1",
		Model:      "test-model",
		APIKeyFile: keyFile,
		Mode:       "cleanup",
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	result, err := processor.Process(context.Background(), "嗯 你好")
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if result != "你好，世界。" {
		t.Fatalf("result = %q", result)
	}
}

func TestOpenAIHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()
	processor, err := NewOpenAI(OpenAIConfig{BaseURL: server.URL, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = processor.Process(context.Background(), "hello")
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("err = %v", err)
	}
}

// TestOpenAIHTTPErrorOmitsBody pins the rule that a provider body never rides
// into an error: a rejected request commonly quotes the text that tripped the
// filter, and errors are logged by the caller (SEC-02).
func TestOpenAIHTTPErrorOmitsBody(t *testing.T) {
	const secret = "你好世界"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","code":"content_filter","message":"rejected: ` + secret + `"}}`))
	}))
	defer server.Close()
	processor, err := NewOpenAI(OpenAIConfig{BaseURL: server.URL, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = processor.Process(context.Background(), secret)
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "rejected") {
		t.Fatalf("error carries provider prose: %v", err)
	}
	if !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "content_filter") {
		t.Fatalf("error lost the diagnosis: %v", err)
	}
}

func TestOpenAIPing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}]}`))
	}))
	defer server.Close()
	processor, err := NewOpenAI(OpenAIConfig{BaseURL: server.URL, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	latency, err := processor.Ping(context.Background())
	if err != nil || latency <= 0 {
		t.Fatalf("latency=%v err=%v", latency, err)
	}
}

// TestProcessModeConcurrentKeepsEachMode pins the S5 concurrency contract:
// ProcessMode must not mutate shared state — two callers with different modes
// may run at the same time and each request has to carry its own system prompt.
// The body's user text names the mode the call asked for (P1 fix).
func TestProcessModeConcurrentKeepsEachMode(t *testing.T) {
	type call struct {
		text string
		mode string
	}
	want := map[string]string{}
	for _, mode := range []string{"format", "translate", "cleanup"} {
		want[mode] = systemPrompt(mode, "")
	}
	var mu sync.Mutex
	got := map[string]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		sys, user := "", ""
		for _, m := range body.Messages {
			switch m.Role {
			case "system":
				sys = m.Content
			case "user":
				user = m.Content
			}
		}
		mu.Lock()
		got[user] = sys
		mu.Unlock()
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer server.Close()

	processor, err := NewOpenAI(OpenAIConfig{BaseURL: server.URL, Model: "m", Mode: "cleanup"})
	if err != nil {
		t.Fatal(err)
	}
	calls := []call{{"format", "format"}, {"translate", "translate"}, {"cleanup", "cleanup"}}
	var wg sync.WaitGroup
	for _, c := range calls {
		wg.Add(1)
		go func(c call) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				if _, err := processor.ProcessMode(context.Background(), c.text, c.mode); err != nil {
					t.Error(err)
					return
				}
			}
		}(c)
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	for _, c := range calls {
		if got[c.text] != want[c.mode] {
			t.Fatalf("request for %q carried system prompt of another mode:\n got %q\nwant %q",
				c.text, got[c.text], want[c.mode])
		}
	}
}

func TestExpandHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, tc := range []struct{ in, want string }{
		{"~/key", filepath.Join(home, "key")},
		{"~/nested/dir/key", filepath.Join(home, "nested", "dir", "key")},
		{"/abs/key", "/abs/key"},
		{"~", "~"},
		{"~user/key", "~user/key"},
		{"", ""},
	} {
		if got := expandHome(tc.in); got != tc.want {
			t.Fatalf("expandHome(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	t.Setenv("HOME", "")
	if got := expandHome("~/key"); got != "~/key" {
		t.Fatalf("expandHome with empty HOME = %q, want it unchanged", got)
	}
}

func TestBuildReadsTildeKeyFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, "llm.key"), []byte("tilde-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tilde-key" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer server.Close()
	processor, err := Build(config.LLMConfig{
		Enabled:    true,
		BaseURL:    server.URL + "/v1",
		Model:      "m",
		APIKeyFile: "~/llm.key",
		Mode:       "cleanup",
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if _, err := processor.Process(context.Background(), "hi"); err != nil {
		t.Fatalf("Process: %v", err)
	}
}

func TestBuildKeyFileErrors(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(config.LLMConfig{
		Enabled: true, BaseURL: "http://x", Model: "m", APIKeyFile: empty,
	}); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("empty key file: err = %v", err)
	}
	if _, err := Build(config.LLMConfig{
		Enabled: true, BaseURL: "http://x", Model: "m", APIKeyFile: filepath.Join(dir, "nope"),
	}); err == nil || !strings.Contains(err.Error(), "read llm API key") {
		t.Fatalf("missing key file: err = %v", err)
	}
}

func TestBuildRequiresBaseURLAndModel(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(keyFile, []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(config.LLMConfig{Enabled: true, Model: "m", APIKeyFile: keyFile}); err == nil ||
		!strings.Contains(err.Error(), "base_url is required") {
		t.Fatalf("err = %v", err)
	}
	if _, err := Build(config.LLMConfig{Enabled: true, BaseURL: "http://x", APIKeyFile: keyFile}); err == nil ||
		!strings.Contains(err.Error(), "model is required") {
		t.Fatalf("err = %v", err)
	}
	if _, err := NewOpenAI(OpenAIConfig{BaseURL: "://bad", Model: "m"}); err == nil {
		t.Fatal("want an error for an unparseable base_url")
	}
}

func TestDiagnoseDisabled(t *testing.T) {
	got := Diagnose(config.LLMConfig{Enabled: false})
	if len(got) != 1 || !got[0].OK || !strings.Contains(got[0].Detail, "disabled") {
		t.Fatalf("got %+v", got)
	}
}

func TestDiagnoseMissingFields(t *testing.T) {
	got := Diagnose(config.LLMConfig{Enabled: true})
	failures := 0
	for _, d := range got {
		if !d.OK {
			failures++
		}
	}
	if failures != 2 {
		t.Fatalf("want base_url and model failures, got %+v", got)
	}
}

func TestDiagnoseKeyFile(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "nope")
	if got := Diagnose(config.LLMConfig{Enabled: true, BaseURL: "http://x", Model: "m", APIKeyFile: missing}); len(got) != 1 ||
		got[0].OK || !strings.Contains(got[0].Detail, missing) {
		t.Fatalf("missing key file: got %+v", got)
	}

	loose := filepath.Join(dir, "loose")
	if err := os.WriteFile(loose, []byte("k"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := Diagnose(config.LLMConfig{Enabled: true, BaseURL: "http://x", Model: "m", APIKeyFile: loose}); len(got) != 1 ||
		!got[0].OK || !strings.Contains(got[0].Detail, "chmod 600") {
		t.Fatalf("loose perms: got %+v", got)
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	tidy := filepath.Join(home, "llm.key")
	if err := os.WriteFile(tidy, []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Diagnose(config.LLMConfig{Enabled: true, BaseURL: "http://x", Model: "m", APIKeyFile: "~/llm.key"}); len(got) != 1 ||
		!got[0].OK || !strings.Contains(got[0].Detail, tidy) {
		t.Fatalf("tilde key file: got %+v", got)
	}

	if got := Diagnose(config.LLMConfig{Enabled: true, BaseURL: "http://x", Model: "m"}); len(got) != 1 ||
		!got[0].OK || !strings.Contains(got[0].Detail, "no API key file") {
		t.Fatalf("no key file: got %+v", got)
	}
}

func TestDecodeContent(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"string", `"hello"`, "hello"},
		{"parts", `[{"text":"你"},{"text":"好"}]`, "你好"},
		{"null", `null`, ""},
		{"absent", ``, ""},
		{"garbage", `{"x":1}`, ""},
	} {
		if got := decodeContent(json.RawMessage(tc.raw)); got != tc.want {
			t.Fatalf("%s: decodeContent(%s) = %q, want %q", tc.name, tc.raw, got, tc.want)
		}
	}
}

func TestSystemPrompt(t *testing.T) {
	if got := systemPrompt("cleanup", "custom"); got != "custom" {
		t.Fatalf("custom prompt overridden: %q", got)
	}
	cleanup := systemPrompt("cleanup", "")
	format := systemPrompt("format", "")
	translate := systemPrompt("translate", "")
	if cleanup == format || cleanup == translate || format == translate {
		t.Fatalf("modes share a prompt:\ncleanup %q\nformat %q\ntranslate %q", cleanup, format, translate)
	}
	if !strings.Contains(translate, "填充词") {
		t.Fatalf("translate should drop the filler words, got %q", translate)
	}
	if got := systemPrompt("unknown", ""); got != cleanup {
		t.Fatalf("unknown mode should fall back to cleanup, got %q", got)
	}
}

func TestRequestShape(t *testing.T) {
	var raw map[string]any
	var body struct {
		Model       string  `json:"model"`
		Temperature float64 `json:"temperature"`
		Messages    []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if err := json.Unmarshal(data, &raw); err != nil {
			t.Error(err)
		}
		if err := json.Unmarshal(data, &body); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer server.Close()
	processor, err := NewOpenAI(OpenAIConfig{BaseURL: server.URL, Model: "shape-model", Mode: "cleanup"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := processor.Process(context.Background(), "hello"); err != nil {
		t.Fatal(err)
	}
	if body.Model != "shape-model" || body.Temperature != 0.2 {
		t.Fatalf("shape = %+v", body)
	}
	// A reasoning model bills its thinking against max_tokens; the cap on the
	// wire is what used to cut rewrite tails mid-sentence.
	if _, onWire := raw["max_tokens"]; onWire {
		t.Fatalf("max_tokens is back on the wire: %v", raw["max_tokens"])
	}
	if len(body.Messages) != 2 || body.Messages[0].Role != "system" || body.Messages[1].Role != "user" ||
		body.Messages[1].Content != "hello" {
		t.Fatalf("messages = %+v", body.Messages)
	}
}

func TestOpenAIEmptyResponses(t *testing.T) {
	for _, tc := range []struct{ name, payload, wantErr string }{
		{"no choices", `{"choices":[]}`, "no choices"},
		{"empty text", `{"choices":[{"message":{"content":""}}]}`, "empty text"},
		{"blank text", `{"choices":[{"message":{"content":"   "}}]}`, "empty text"},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(tc.payload))
		}))
		processor, err := NewOpenAI(OpenAIConfig{BaseURL: server.URL, Model: "m"})
		if err != nil {
			server.Close()
			t.Fatal(err)
		}
		_, err = processor.Process(context.Background(), "hello")
		server.Close()
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Fatalf("%s: err = %v, want it to mention %q", tc.name, err, tc.wantErr)
		}
	}
}

func TestProcessEmptyTextSkipsRequest(t *testing.T) {
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer server.Close()
	processor, err := NewOpenAI(OpenAIConfig{BaseURL: server.URL, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"", "   ", "\n\t"} {
		out, err := processor.Process(context.Background(), text)
		if err != nil || out != "" {
			t.Fatalf("Process(%q) = %q, %v", text, out, err)
		}
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("empty text still dialed the provider: %d hits", hits)
	}
}

func TestProcessTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"late"}}]}`))
	}))
	defer server.Close()
	processor, err := NewOpenAI(OpenAIConfig{BaseURL: server.URL, Model: "m", Timeout: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := processor.Process(context.Background(), "hello"); err == nil {
		t.Fatal("want a timeout error")
	}
}

func TestProcessModeEmptyFallsBackToConfigured(t *testing.T) {
	var sys string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		for _, m := range body.Messages {
			if m.Role == "system" {
				sys = m.Content
			}
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer server.Close()
	processor, err := NewOpenAI(OpenAIConfig{BaseURL: server.URL, Model: "m", Mode: "format"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := processor.ProcessMode(context.Background(), "hi", "  "); err != nil {
		t.Fatal(err)
	}
	if sys != systemPrompt("format", "") {
		t.Fatalf("system prompt = %q, want the configured mode's", sys)
	}
}

func TestNameAndClose(t *testing.T) {
	processor, err := NewOpenAI(OpenAIConfig{BaseURL: "http://127.0.0.1:1", Model: "some-model"})
	if err != nil {
		t.Fatal(err)
	}
	if got := processor.Name(); got != "llm some-model" {
		t.Fatalf("Name() = %q", got)
	}
	if err := processor.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
