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
	order := normalizeHistoryOrder(string(c.Query("order")))
	afterTime, errAfter := parseOptionalTime(string(c.Query("started_at_or_after")))
	beforeTime, errBefore := parseOptionalTime(string(c.Query("ended_at_before")))
	if errAfter != nil || errBefore != nil {
		c.JSON(consts.StatusBadRequest, reply{Error: "invalid RFC3339 timestamp filter"})
		return
	}
	cursorAt, cursorID, okCursor := decodeKeysetCursor(strings.TrimSpace(string(c.Query("cursor"))), order)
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
		src := strings.TrimSpace(entry.Source)
		if src == "" {
			src = "remote"
		}
		if sourceFilter != "" &&
			!strings.EqualFold(src, sourceFilter) &&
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
		if matched[i].At.Equal(matched[j].At) {
			if order == "asc" {
				return matched[i].ID < matched[j].ID
			}
			return matched[i].ID > matched[j].ID
		}
		if order == "asc" {
			return matched[i].At.Before(matched[j].At)
		}
		return matched[i].At.After(matched[j].At)
	})

	// Keyset filter avoids duplicating or skipping rows when new dictations
	// arrive or older rows evict between pages.
	if !cursorAt.IsZero() {
		filtered := matched[:0]
		for _, entry := range matched {
			if order == "asc" {
				if entry.At.After(cursorAt) || (entry.At.Equal(cursorAt) && entry.ID > cursorID) {
					filtered = append(filtered, entry)
				}
			} else {
				if entry.At.Before(cursorAt) || (entry.At.Equal(cursorAt) && entry.ID < cursorID) {
					filtered = append(filtered, entry)
				}
			}
		}
		matched = filtered
	}

	hasMore := len(matched) > limit
	var page []history.Entry
	nextCursor := ""
	if hasMore {
		page = matched[:limit]
		last := page[len(page)-1]
		nextCursor = encodeKeysetCursor(order, last.At, last.ID)
	} else {
		page = matched
	}
	out := make([]core.AgentEntryView, 0, len(page))
	for _, entry := range page {
		out = append(out, publicEntry(entry))
	}
	tool := strings.TrimSpace(string(c.Request.Header.Peek("X-MCP-Tool")))
	if tool == "" {
		tool = "history_list"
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
		if sources[i].Source != sources[j].Source {
			return sources[i].Source < sources[j].Source
		}
		return sources[i].SourceName < sources[j].SourceName
	})
	s.deps.MCPAudit(info, "list_transcript_sources", len(sources))
	c.JSON(consts.StatusOK, core.AgentSourcesView{OK: true, Sources: sources})
}

func normalizeHistoryOrder(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "asc", "ascending":
		return "asc"
	default:
		return "desc"
	}
}

func parseOptionalTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339, raw)
}

func encodeKeysetCursor(order string, at time.Time, id string) string {
	payload := "v2|" + order + "|" + strconv.FormatInt(at.UTC().UnixNano(), 10) + "|" + id
	return base64.RawURLEncoding.EncodeToString([]byte(payload))
}

func decodeKeysetCursor(raw, expectedOrder string) (time.Time, string, bool) {
	if raw == "" {
		return time.Time{}, "", true
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return time.Time{}, "", false
	}
	parts := strings.SplitN(string(data), "|", 4)
	if len(parts) != 4 || parts[0] != "v2" || parts[1] != expectedOrder {
		return time.Time{}, "", false
	}
	ns, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return time.Time{}, "", false
	}
	return time.Unix(0, ns).UTC(), parts[3], true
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
