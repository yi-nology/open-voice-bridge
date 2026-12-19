package runtime

import (
	"context"
	"strings"

	oeerrors "github.com/oekit/pkg/errors"

	"github.com/yi-nology/open-voice-bridge/internal/config"
	"github.com/yi-nology/open-voice-bridge/internal/core"
	"github.com/yi-nology/open-voice-bridge/internal/freefall"
)

// FreefallBackend connects the external Freefall CLI manager to the admin UI
// and phone WebSocket without leaking process mechanics into edge packages.
type FreefallBackend struct {
	Manager *freefall.Manager
}

func (b FreefallBackend) State() core.FreefallStateView {
	if b.Manager == nil {
		return core.FreefallStateView{}
	}
	return b.Manager.State()
}

func (b FreefallBackend) Snapshot() core.FreefallSnapshot {
	if b.Manager == nil {
		return core.FreefallSnapshot{}
	}
	return b.Manager.Snapshot()
}

func (b FreefallBackend) UpdateConfig(cfg config.FreefallConfig) error {
	if b.Manager == nil {
		return nil
	}
	return b.Manager.UpdateConfig(cfg)
}

func (b FreefallBackend) Check() core.FreefallCheckView {
	if b.Manager == nil {
		return freefall.Check(config.DefaultFreefall())
	}
	return b.Manager.Check()
}

func (b FreefallBackend) Start(ctx context.Context, prompt string) error {
	if b.Manager == nil {
		return freefall.ErrDisabled
	}
	return b.Manager.Start(ctx, prompt)
}

func (b FreefallBackend) Send(ctx context.Context, text string) error {
	if b.Manager == nil {
		return freefall.ErrDisabled
	}
	return b.Manager.Send(ctx, text)
}

func (b FreefallBackend) Stop(ctx context.Context) error {
	if b.Manager == nil {
		return nil
	}
	return b.Manager.Stop(ctx)
}

func (b FreefallBackend) Clear(ctx context.Context) error {
	if b.Manager == nil {
		return freefall.ErrDisabled
	}
	return b.Manager.Clear(ctx)
}

func (b FreefallBackend) Overlay(ctx context.Context, visible bool) error {
	if b.Manager == nil {
		return freefall.ErrDisabled
	}
	return b.Manager.Overlay(ctx, visible)
}

// Action handles string action names from voice commands and phone WS frames
// ("start", "stop", "toggle", "clear", "send").
func (b FreefallBackend) Action(ctx context.Context, action, arg string) error {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "start":
		return b.Start(ctx, "")
	case "stop":
		return b.Stop(ctx)
	case "toggle":
		if b.Manager == nil {
			return freefall.ErrDisabled
		}
		_, err := b.Manager.Toggle(ctx)
		return err
	case "clear":
		return b.Clear(ctx)
	case "send":
		return b.Send(ctx, arg)
	default:
		return oeerrors.Newf("unknown freefall action %q", action)
	}
}
