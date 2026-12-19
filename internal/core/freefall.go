package core

// FreefallStateView is the wire view of the optional external Freefall CLI
// session manager (colonelpanic8/freefall --interactive).
type FreefallStateView struct {
	Enabled        bool   `json:"enabled"`
	Running        bool   `json:"running"`
	Ready          bool   `json:"ready"`
	Connecting     bool   `json:"connecting"`
	Binary         string `json:"binary"`
	Mode           string `json:"mode"`
	Context        string `json:"context"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	PlayAudio      bool   `json:"play_audio"`
	Overlay        bool   `json:"overlay"`
	CommandPrefix  string `json:"command_prefix"`
	LastReply      string `json:"last_reply,omitempty"`
	LastAction     string `json:"last_action,omitempty"`
	LastError      string `json:"last_error,omitempty"`
	StartedAt      string `json:"started_at,omitempty"`
}

// FreefallCheckView reports whether the host has the freefall binaries and
// Codex credentials ready without reading or exposing secret material.
type FreefallCheckView struct {
	OK             bool   `json:"ok"`
	Binary         string `json:"binary"`
	ResolvedBinary string `json:"resolved_binary,omitempty"`
	RTCSibling     string `json:"rtc_sibling,omitempty"`
	BinaryOK       bool   `json:"binary_ok"`
	RTCOK          bool   `json:"rtc_ok"`
	AuthOK         bool   `json:"auth_ok"`
	AuthSource     string `json:"auth_source,omitempty"`
	Detail         string `json:"detail,omitempty"`
}

// FreefallSnapshot is the compact live state included in SSE snapshots (I4).
type FreefallSnapshot struct {
	Enabled   bool   `json:"enabled"`
	Running   bool   `json:"running"`
	Ready     bool   `json:"ready"`
	LastReply string `json:"last_reply,omitempty"`
}

// FreefallEvent publishes live updates from the external Freefall session
// onto the admin SSE stream and connected phone remotes.
type FreefallEvent struct {
	Event   string `json:"event"` // "freefall"
	Kind    string `json:"kind"`  // "state" | "reply" | "clear" | "action" | "error" | "done" | "sent"
	Text    string `json:"text,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Running bool   `json:"running"`
	Ready   bool   `json:"ready"`
	At      string `json:"at"`
}
