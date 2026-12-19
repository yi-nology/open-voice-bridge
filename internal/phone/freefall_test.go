package phone

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yi-nology/open-voice-bridge/internal/core"
)

func TestPhoneFreefallControlAndBroadcast(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	env := newTestEnv(t, ServerConfig{
		FreefallEnabled: func() bool { return true },
		FreefallRunning: func() bool { return false },
		FreefallAction: func(_ context.Context, action, text string) error {
			mu.Lock()
			calls = append(calls, action+":"+text)
			mu.Unlock()
			return nil
		},
	})
	_, ticket, _ := pairAndTicket(t, env, "客厅手机")

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, env.wsURL(ticket), &websocket.DialOptions{
		HTTPHeader: map[string][]string{"Origin": {env.http.URL}},
	})
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	// Ready frame advertises freefall_enabled.
	ready := readMessage(t, ctx, conn)
	if ready["type"] != "ready" || ready["freefall_enabled"] != true {
		t.Fatalf("ready = %+v, want freefall_enabled=true", ready)
	}

	// Phone sends freefall action over WS.
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"freefall","action":"send","text":"最小化当前窗口"}`)); err != nil {
		t.Fatalf("write freefall: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(calls)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	got := append([]string(nil), calls...)
	mu.Unlock()
	if len(got) != 1 || got[0] != "send:最小化当前窗口" {
		t.Fatalf("freefall calls = %v, want [send:最小化当前窗口]", got)
	}

	// Server broadcasts Freefall reply event to the phone.
	env.server.BroadcastFreefall(ctx, core.FreefallEvent{
		Event:   "freefall",
		Kind:    "reply",
		Text:    "已完成",
		Running: true,
		Ready:   true,
		At:      time.Now().Format(time.RFC3339),
	})
	_, raw, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read broadcast: %v", err)
	}
	var ff struct {
		Type    string `json:"type"`
		Kind    string `json:"kind"`
		Text    string `json:"text"`
		Running bool   `json:"running"`
	}
	if err := json.Unmarshal(raw, &ff); err != nil {
		t.Fatalf("unmarshal broadcast: %v", err)
	}
	if ff.Type != "freefall" || ff.Kind != "reply" || ff.Text != "已完成" || !ff.Running {
		t.Fatalf("broadcast frame = %+v", ff)
	}
}
