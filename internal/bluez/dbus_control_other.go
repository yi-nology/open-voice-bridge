//go:build !linux

package bluez

// MicControlHandlers connects the D-Bus control surface to the running agent.
type MicControlHandlers struct {
	State    func() string
	MicOpen  func() error
	MicClose func() error
}

type dbusBridge struct{}

func StartDBusControl(MicControlHandlers) (*dbusBridge, error) { return nil, ErrUnsupported }
func (b *dbusBridge) Close() error                             { return nil }
func (b *dbusBridge) NotifyState(string)                       {}
