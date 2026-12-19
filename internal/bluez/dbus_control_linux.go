//go:build linux

package bluez

import (
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/oekit/logx"
)

var dbusLog = logx.Delegating("bluez-dbus")

const (
	bridgeBusName = "org.xiaoyao.Bridge"
	bridgePath    = dbus.ObjectPath("/org/xiaoyao/Bridge")
	bridgeIface   = "org.xiaoyao.Bridge1"
)

// MicControlHandlers connects the Linux session D-Bus interface
// (org.xiaoyao.Bridge1, matching GetSayAll/ATVVoice) to the running agent.
type MicControlHandlers struct {
	State    func() string
	MicOpen  func() error
	MicClose func() error
}

type dbusBridge struct {
	mu       sync.RWMutex
	conn     *dbus.Conn
	handlers MicControlHandlers
}

// StartDBusControl exports org.xiaoyao.Bridge1 on the user's session bus so
// scripts, desktop widgets, or CLI (`busctl --user call ...`) can open, close,
// or toggle the remote microphone.
func StartDBusControl(handlers MicControlHandlers) (*dbusBridge, error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, err
	}
	b := &dbusBridge{conn: conn, handlers: handlers}
	if err := conn.Export(b, bridgePath, bridgeIface); err != nil {
		return nil, err
	}
	reply, err := conn.RequestName(bridgeBusName, dbus.NameFlagReplaceExisting)
	if err != nil {
		_ = conn.Export(nil, bridgePath, bridgeIface)
		return nil, err
	}
	if reply != dbus.RequestNameReplyPrimaryOwner && reply != dbus.RequestNameReplyAlreadyOwner {
		dbusLog.Warn("session bus name unavailable", "name", bridgeBusName, "reply", reply)
		_ = conn.Export(nil, bridgePath, bridgeIface)
		return nil, nil
	}
	dbusLog.Info("ATVV D-Bus control ready", "name", bridgeBusName)
	return b, nil
}

// Close releases the exported session D-Bus object and bus name.
func (b *dbusBridge) Close() error {
	if b == nil || b.conn == nil {
		return nil
	}
	_, _ = b.conn.ReleaseName(bridgeBusName)
	return b.conn.Export(nil, bridgePath, bridgeIface)
}

// NotifyState emits MicStateChanged(state) on org.xiaoyao.Bridge1.
func (b *dbusBridge) NotifyState(state string) {
	if b == nil || b.conn == nil {
		return
	}
	_ = b.conn.Emit(bridgePath, bridgeIface+".MicStateChanged", state)
}

func (b *dbusBridge) MicOpen() *dbus.Error {
	b.mu.RLock()
	fn := b.handlers.MicOpen
	b.mu.RUnlock()
	if fn != nil {
		if err := fn(); err != nil {
			return dbus.MakeFailedError(err)
		}
	}
	return nil
}

func (b *dbusBridge) MicClose() *dbus.Error {
	b.mu.RLock()
	fn := b.handlers.MicClose
	b.mu.RUnlock()
	if fn != nil {
		if err := fn(); err != nil {
			return dbus.MakeFailedError(err)
		}
	}
	return nil
}

func (b *dbusBridge) MicToggle() (string, *dbus.Error) {
	b.mu.RLock()
	stateFn := b.handlers.State
	openFn := b.handlers.MicOpen
	closeFn := b.handlers.MicClose
	b.mu.RUnlock()
	current := "disconnected"
	if stateFn != nil {
		current = stateFn()
	}
	switch current {
	case "streaming":
		if closeFn != nil {
			if err := closeFn(); err != nil {
				return current, dbus.MakeFailedError(err)
			}
		}
		return "closing", nil
	default:
		if openFn != nil {
			if err := openFn(); err != nil {
				return current, dbus.MakeFailedError(err)
			}
		}
		return "opening", nil
	}
}
