package ui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"github.com/yi-nology/open-voice-bridge/internal/core"
	"github.com/yi-nology/open-voice-bridge/internal/history"
	"github.com/yi-nology/open-voice-bridge/internal/redact"
)

func bearerToken(c *app.RequestContext) string {
	auth := strings.TrimSpace(string(c.Request.Header.Peek("Authorization")))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return ""
}

// AgentVerify tells a fresh MCP session whose grant it is using.
func (s *Server) AgentVerify(ctx context.Context, c *app.RequestContext) {
	info, ok := s.deps.MCPVerify(bearerToken(c))
	if !ok {
		c.JSON(consts.StatusUnauthorized, reply{Error: "unknown or revoked token"})
		return
	}
	c.JSON(consts.StatusOK, core.AgentIdentityView{OK: true, ID: info.ID, Label: info.Label})
}

// AgentHistory serves dictation history to an authorised AI client. Device
// addresses are redacted exactly like the diagnostics summary; the audit
// records counts only. Supports optional time bounds, source filter, order
// (desc|asc), and opaque offset cursor pagination (GetSayAll/sayall-mcp parity).
func (s *Server) AgentHistory(ctx context.Context, c *app.RequestContext) {
	info, ok := s.deps.MCPVerify(bearerToken(c))
	if !ok {
		c.JSON(consts.StatusUnauthorized, reply{Error: "unknown or revoked token"})
		return
	}
	limit := queryInt(c, "limit", 20, 500)
	query := strings.TrimSpace(string(c.Query("q")))
	sourceFilter := strings.ToLower(strings.TrimSpace(string(c.Query("source"))))
	order := strings.ToLower(strings.TrimSpace(string(c.Query("order"))))
	if order != "asc" && order != "desc" {
		order = "desc"
	}
	afterTime, errAfter := parseOptionalTime(string(c.Query("started_at_or_after")))
	beforeTime, errBefore := parseOptionalTime(string(c.Query("ended_at_before")))
	if errAfter != nil || errBefore != nil {
		c.JSON(consts.StatusBadRequest, reply{Error: "invalid RFC3339 timestamp filter"})
		return
	}
	offset, okCursor := decodeCursor(strings.TrimSpace(string(c.Query("cursor"))))
	if !okCursor {
		c.JSON(consts.StatusBadRequest, reply{Error: "invalid cursor"})
		return
	}

	raw := s.deps.History(ctx)
	matched := make([]history.Entry, 0, len(raw))
	for _, entry := range raw {
		if query != "" && !strings.Contains(strings.ToLower(entry.Text), strings.ToLower(query)) {
			continue
		}
		if sourceFilter != "" &&
			!strings.EqualFold(entry.Source, sourceFilter) &&
			!strings.EqualFold(entry.SourceName, sourceFilter) {
			continue
		}
		if !afterTime.IsZero() && entry.At.Before(afterTime) {
			continue
		}
		if !beforeTime.IsZero() && !entry.At.Before(beforeTime) {
			continue
		}
		matched = append(matched, entry)
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if order == "asc" {
			return matched[i].At.Before(matched[j].At)
		}
		return matched[i].At.After(matched[j].At)
	})
	if offset > len(matched) {
		offset = len(matched)
	}
	end := offset + limit
	hasMore := false
	nextCursor := ""
	if end < len(matched) {
		hasMore = true
		nextCursor = encodeCursor(end)
	} else {
		end = len(matched)
	}
	page := matched[offset:end]
	out := make([]core.AgentEntryView, 0, len(page))
	for _, entry := range page {
		out = append(out, publicEntry(entry))
	}
	tool := "history_list"
	if query != "" || sourceFilter != "" || !afterTime.IsZero() || !beforeTime.IsZero() || order == "asc" || nextCursor != "" {
		tool = "query_transcripts"
		if query != "" {
			tool = "history_search"
		}
	}
	s.deps.MCPAudit(info, tool, len(out))
	c.JSON(consts.StatusOK, core.AgentHistoryView{
		OK:         true,
		Entries:    out,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	})
}

// AgentSources lists input sources present in local history (counts and time
// ranges only, never transcript content — matching GetSayAll/sayall-mcp).
func (s *Server) AgentSources(ctx context.Context, c *app.RequestContext) {
	info, ok := s.deps.MCPVerify(bearerToken(c))
	if !ok {
		c.JSON(consts.StatusUnauthorized, reply{Error: "unknown or revoked token"})
		return
	}
	entries := s.deps.History(ctx)
	byKey := map[string]*core.AgentSourceSummaryView{}
	for _, entry := range entries {
		src := strings.TrimSpace(entry.Source)
		if src == "" {
			src = "remote"
		}
		name := strings.TrimSpace(entry.SourceName)
		key := src + "|" + name
		item, exists := byKey[key]
		if !exists {
			item = &core.AgentSourceSummaryView{
				Source:     src,
				SourceName: name,
				EarliestAt: entry.At,
				LatestAt:   entry.At,
			}
			byKey[key] = item
		}
		item.RecordCount++
		if entry.At.Before(item.EarliestAt) {
			item.EarliestAt = entry.At
		}
		if entry.At.After(item.LatestAt) {
			item.LatestAt = entry.At
		}
	}
	sources := make([]core.AgentSourceSummaryView, 0, len(byKey))
	for _, item := range byKey {
		sources = append(sources, *item)
	}
	sort.Slice(sources, func(i, j int) bool {
		if sources[i].RecordCount != sources[j].RecordCount {
			return sources[i].RecordCount > sources[j].RecordCount
		}
		return sources[i].Source < sources[j].Source
	})
	s.deps.MCPAudit(info, "list_transcript_sources", len(sources))
	c.JSON(consts.StatusOK, core.AgentSourcesView{OK: true, Sources: sources})
}

func parseOptionalTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339, raw)
}

func encodeCursor(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte("v1:" + strconv.Itoa(offset)))
}

func decodeCursor(raw string) (int, bool) {
	if raw == "" {
		return 0, true
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || !strings.HasPrefix(string(data), "v1:") {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(string(data), "v1:"))
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// AgentStats serves the cumulative counters (counts only, never content).
func (s *Server) AgentStats(ctx context.Context, c *app.RequestContext) {
	info, ok := s.deps.MCPVerify(bearerToken(c))
	if !ok {
		c.JSON(consts.StatusUnauthorized, reply{Error: "unknown or revoked token"})
		return
	}
	snap := s.deps.Stats()
	s.deps.MCPAudit(info, "usage_stats", 0)
	c.JSON(consts.StatusOK, history.StatsView{OK: true, UsageStats: snap})
}

// publicEntry is the client-facing shape: the spoken text and its metadata,
// with the device address redacted (SEC-02).
func publicEntry(entry history.Entry) core.AgentEntryView {
	return core.AgentEntryView{
		ID:         entry.ID,
		Text:       entry.Text,
		At:         entry.At,
		Provider:   entry.Provider,
		Language:   entry.Language,
		Source:     entry.Source,
		SourceName: entry.SourceName,
		Processed:  entry.Processed,
		Address:    redact.MAC(entry.Address),
	}
}

// MCPTokens lists the current grants (never verifier material).
func (s *Server) MCPTokens(ctx context.Context, c *app.RequestContext) {
	c.JSON(consts.StatusOK, s.deps.MCPListTokens())
}

// MCPCreateToken mints a grant; the raw token is in the response exactly once.
func (s *Server) MCPCreateToken(ctx context.Context, c *app.RequestContext) {
	var body struct {
		Label string `json:"label"`
	}
	if err := json.Unmarshal(c.Request.Body(), &body); err != nil {
		c.JSON(consts.StatusBadRequest, reply{Error: "bad json"})
		return
	}
	resp, err := s.deps.MCPCreateToken(body.Label)
	if err != nil {
		c.JSON(consts.StatusBadRequest, reply{Error: err.Error()})
		return
	}
	c.JSON(consts.StatusOK, resp)
}

// MCPRevokeToken retires a grant immediately.
func (s *Server) MCPRevokeToken(ctx context.Context, c *app.RequestContext) {
	var body struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(c.Request.Body(), &body); err != nil || strings.TrimSpace(body.ID) == "" {
		c.JSON(consts.StatusBadRequest, reply{Error: "id is required"})
		return
	}
	c.JSON(consts.StatusOK, s.deps.MCPRevokeToken(body.ID))
}

func queryInt(c *app.RequestContext, key string, fallback, max int) int {
	value := 0
	for _, ch := range string(c.Query(key)) {
		if ch < '0' || ch > '9' {
			return fallback
		}
		value = value*10 + int(ch-'0')
		if value > max {
			return max
		}
	}
	if value == 0 {
		return fallback
	}
	return value
}
