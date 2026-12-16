package ui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"github.com/yi-nology/open-voice-bridge/internal/config"
	"github.com/yi-nology/open-voice-bridge/internal/core"
)

func TestAgentHistoryPaginationAndSources(t *testing.T) {
	var audited []string
	s := New(agentDeps(&audited))
	srv := server.New()
	srv.Use(s.Security)
	srv.GET("/api/agent/history", s.AgentHistory)
	srv.GET("/api/agent/sources", s.AgentSources)

	auth := ut.Header{Key: "Authorization", Value: "Bearer good-token"}

	// Sources summary aggregates counts without transcript text.
	resp := ut.PerformRequest(srv.Engine, "GET", "http://127.0.0.1:8787/api/agent/sources", nil, auth)
	if resp.Code != consts.StatusOK {
		t.Fatalf("sources = %d %s", resp.Code, resp.Body.String())
	}
	if !strings.Contains(resp.Body.String(), `"record_count":2`) {
		t.Fatalf("sources body = %s", resp.Body.String())
	}
	if strings.Contains(resp.Body.String(), "你好世界") {
		t.Fatalf("sources must never contain transcript text: %s", resp.Body.String())
	}

	// Cursor pagination in ascending order.
	resp = ut.PerformRequest(srv.Engine, "GET", "http://127.0.0.1:8787/api/agent/history?order=asc&limit=1", nil, auth)
	if resp.Code != consts.StatusOK {
		t.Fatalf("page 1 = %d %s", resp.Code, resp.Body.String())
	}
	var page1 core.AgentHistoryView
	if err := json.Unmarshal(resp.Body.Bytes(), &page1); err != nil {
		t.Fatal(err)
	}
	if len(page1.Entries) != 1 || page1.Entries[0].Text != "你好世界" || !page1.HasMore || page1.NextCursor == "" {
		t.Fatalf("page 1 = %+v", page1)
	}

	resp = ut.PerformRequest(srv.Engine, "GET", "http://127.0.0.1:8787/api/agent/history?order=asc&limit=1&cursor="+page1.NextCursor, nil, auth)
	var page2 core.AgentHistoryView
	if err := json.Unmarshal(resp.Body.Bytes(), &page2); err != nil {
		t.Fatal(err)
	}
	if len(page2.Entries) != 1 || page2.Entries[0].Text != "明天天气" || page2.HasMore {
		t.Fatalf("page 2 = %+v", page2)
	}

	// Time filter excludes earlier entries.
	after := time.Unix(1_700_000_050, 0).UTC().Format(time.RFC3339)
	resp = ut.PerformRequest(srv.Engine, "GET", "http://127.0.0.1:8787/api/agent/history?started_at_or_after="+after, nil, auth)
	var filtered core.AgentHistoryView
	if err := json.Unmarshal(resp.Body.Bytes(), &filtered); err != nil {
		t.Fatal(err)
	}
	if len(filtered.Entries) != 1 || filtered.Entries[0].Text != "明天天气" {
		t.Fatalf("filtered = %+v", filtered)
	}
}

func TestClientConfigSnippetIncludesCodexTOML(t *testing.T) {
	cfg := core.ClientConfigSnippet("Codex CLI", "/usr/local/bin/xiaoyao", "tok123")
	if !strings.Contains(cfg.CodexTOML, `[mcp_servers.codex_cli]`) ||
		!strings.Contains(cfg.CodexTOML, `"/usr/local/bin/xiaoyao"`) ||
		!strings.Contains(cfg.CodexTOML, `"tok123"`) {
		t.Fatalf("unexpected CodexTOML: %q", cfg.CodexTOML)
	}
}

func TestSayAllPresetsRoute(t *testing.T) {
	s := New(Deps{
		SayAllPresets: func() []config.SayAllPreset {
			return config.SayAllBuiltinPresets()
		},
	})
	srv := server.New()
	srv.Use(s.Security)
	srv.GET("/api/keymap/sayall/presets", s.SayAllPresets)
	resp := ut.PerformRequest(srv.Engine, "GET", "http://127.0.0.1:8787/api/keymap/sayall/presets", nil)
	if resp.Code != consts.StatusOK || !strings.Contains(resp.Body.String(), "sayall-codex") {
		t.Fatalf("presets = %d %s", resp.Code, resp.Body.String())
	}
}
