package phone

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/yi-nology/open-voice-bridge/internal/core"
)

// handleFreefall executes one phone-initiated Freefall action ("start", "stop",
// "clear", "send") through the composition root's callback.
func (s *Server) handleFreefall(ctx context.Context, active *activeConn, msg controlMessage) {
	if s.cfg.FreefallAction == nil || (s.cfg.FreefallEnabled != nil && !s.cfg.FreefallEnabled()) {
		active.send(ctx, errorFrame("freefall_disabled", "AI 助手未启用"))
		return
	}
	action := strings.ToLower(strings.TrimSpace(msg.Action))
	switch action {
	case "start", "stop", "clear", "send":
	default:
		active.send(ctx, errorFrame("bad_message", "unknown freefall action"))
		return
	}
	if err := s.cfg.FreefallAction(ctx, action, msg.Text); err != nil {
		active.send(ctx, errorFrame("freefall_error", err.Error()))
	}
}

// BroadcastFreefall pushes one Freefall state/reply update to every connected
// phone remote (copies connections under s.mu, writes outside it — R8/I3).
func (s *Server) BroadcastFreefall(ctx context.Context, ev core.FreefallEvent) {
	s.mu.Lock()
	targets := make([]*activeConn, 0, len(s.conns))
	for _, active := range s.conns {
		targets = append(targets, active)
	}
	s.mu.Unlock()
	payload := freefallBody{
		Type:    "freefall",
		Kind:    ev.Kind,
		Text:    ev.Text,
		Detail:  ev.Detail,
		Running: ev.Running,
		Ready:   ev.Ready,
		At:      ev.At,
	}
	for _, active := range targets {
		active.send(ctx, payload)
	}
}

// handlePhrases serves the configured common phrases to an authenticated phone.
func (s *Server) handlePhrases(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if _, ok := s.authenticateRequest(r); !ok {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var items []PhraseItem
	if s.cfg.Phrases != nil {
		items = s.cfg.Phrases()
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(phraseListReply{OK: true, Phrases: items})
}

func (s *Server) authenticateRequest(r *http.Request) (string, bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
		return s.store.Authenticate(strings.TrimSpace(auth[7:]))
	}
	return "", false
}

func (s *Server) handlePhrase(ctx context.Context, active *activeConn, msg controlMessage) {
	if s.cfg.PastePhrase == nil || msg.Slot < 1 {
		active.send(ctx, errorFrame("bad_message", "invalid phrase slot"))
		return
	}
	text, ok := s.cfg.PastePhrase(msg.Slot)
	if !ok {
		active.send(ctx, errorFrame("not_found", "该槽位没有短语"))
		return
	}
	active.send(ctx, phraseAckBody{Type: "phrase_ack", Slot: msg.Slot, Text: text})
}

// BroadcastPhrasePicker asks every connected phone to open its common-phrase
// picker sheet when the remote's phrase-picker key is pressed (F21).
func (s *Server) BroadcastPhrasePicker(ctx context.Context, at string) {
	s.mu.Lock()
	targets := make([]*activeConn, 0, len(s.conns))
	for _, active := range s.conns {
		targets = append(targets, active)
	}
	s.mu.Unlock()
	payload := phrasePickerBody{Type: "phrase_picker", At: at}
	for _, active := range targets {
		active.send(ctx, payload)
	}
}
