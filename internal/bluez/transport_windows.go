//go:build windows

package bluez

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	oeerrors "github.com/oekit/pkg/errors"
)

//go:embed winrt_bridge.ps1
var winrtBridgeScript string

const (
	winRTConnectTimeout = 10 * time.Second
	winRTCloseTimeout   = 2 * time.Second
)

// Transport drives Windows 10/11 WinRT BLE GATT (ATVV service ab5e0001) over
// the embedded PowerShell WinRT helper with zero cgo or third-party modules.
type Transport struct {
	address string

	mu        sync.RWMutex
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	writeMu   sync.Mutex
	onAudio   func([]byte)
	onControl func([]byte)
	onKeys    func(source string, data []byte)

	connected      bool
	closed         bool
	disconnected   chan struct{}
	disconnectOnce sync.Once
	done           chan struct{}
	doneOnce       sync.Once
}

func New(address string) *Transport {
	return &Transport{
		address:      address,
		disconnected: make(chan struct{}),
		done:         make(chan struct{}),
	}
}

func (t *Transport) Disconnected() <-chan struct{} { return t.disconnected }

func (t *Transport) signalDisconnected() {
	t.disconnectOnce.Do(func() { close(t.disconnected) })
}

func (t *Transport) Connect(ctx context.Context) error {
	if _, err := macToUint64(t.address); err != nil {
		return err
	}
	psBin, err := findPowerShell()
	if err != nil {
		return err
	}
	cmd := exec.Command(psBin,
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-Command", winrtBridgeScript,
		"-Mode", "connect", "-Address", t.address,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return oeerrors.Wrap(err, "winrt stdin pipe")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return oeerrors.Wrap(err, "winrt stdout pipe")
	}
	var stderrBuf boundedBuf
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return oeerrors.Wrap(err, "start winrt BLE bridge")
	}

	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		_ = stdin.Close()
		_ = stdout.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		t.doneOnce.Do(func() { close(t.done) })
		return oeerrors.New("BLE transport already closed")
	}
	t.cmd = cmd
	t.stdin = stdin
	t.mu.Unlock()

	readyCh := make(chan error, 1)
	go t.pumpStdout(stdout, &stderrBuf, readyCh)

	timer := time.NewTimer(winRTConnectTimeout)
	defer timer.Stop()
	select {
	case err := <-readyCh:
		if err != nil {
			_ = t.Close(context.Background())
			return err
		}
		t.mu.Lock()
		if t.closed {
			t.mu.Unlock()
			_ = t.Close(context.Background())
			return oeerrors.New("BLE transport closed during connect")
		}
		t.connected = true
		t.mu.Unlock()
		return nil
	case <-timer.C:
		_ = t.Close(context.Background())
		return oeerrors.New("winrt BLE connect timed out")
	case <-ctx.Done():
		_ = t.Close(context.Background())
		return ctx.Err()
	}
}

type boundedBuf struct {
	mu  sync.Mutex
	buf []byte
}

func (b *boundedBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.buf) < 2048 {
		remain := 2048 - len(b.buf)
		if len(p) > remain {
			b.buf = append(b.buf, p[:remain]...)
		} else {
			b.buf = append(b.buf, p...)
		}
	}
	return len(p), nil
}

func (b *boundedBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.buf))
}

func (t *Transport) pumpStdout(r io.Reader, stderr *boundedBuf, readyCh chan<- error) {
	sentReady := false
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 8192), 256*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		ev, payload, err := parseWinRTLine(line)
		if err != nil {
			continue
		}
		switch ev.Type {
		case "ready":
			if !sentReady {
				sentReady = true
				readyCh <- nil
			}
		case "audio":
			t.mu.RLock()
			cb := t.onAudio
			t.mu.RUnlock()
			if cb != nil && len(payload) > 0 {
				cb(payload)
			}
		case "control":
			t.mu.RLock()
			cb := t.onControl
			t.mu.RUnlock()
			if cb != nil && len(payload) > 0 {
				cb(payload)
			}
		case "error":
			if !sentReady {
				sentReady = true
				readyCh <- oeerrors.New(ev.Msg)
			}
		case "disconnected":
			t.signalDisconnected()
		}
	}
	if !sentReady {
		msg := "winrt BLE bridge exited before ready"
		if detail := stderr.String(); detail != "" {
			msg += ": " + detail
		}
		readyCh <- oeerrors.New(msg)
	}
	t.signalDisconnected()
	t.mu.Lock()
	cmd := t.cmd
	t.mu.Unlock()
	if cmd != nil {
		_ = cmd.Wait()
	}
	t.doneOnce.Do(func() { close(t.done) })
}

func (t *Transport) Subscribe(audio, control func([]byte)) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.connected {
		return oeerrors.New("BLE transport not connected")
	}
	t.onAudio = audio
	t.onControl = control
	return nil
}

func (t *Transport) SubscribeKeys(fn func(source string, data []byte)) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.connected {
		return oeerrors.New("BLE transport not connected")
	}
	t.onKeys = fn
	return nil
}

func (t *Transport) WriteTX(data []byte) error {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	t.mu.RLock()
	stdin := t.stdin
	connected := t.connected
	closed := t.closed
	t.mu.RUnlock()
	if !connected || closed || stdin == nil {
		return oeerrors.New("BLE transport not connected")
	}
	_, err := io.WriteString(stdin, encodeWinRTWriteTX(data)+"\n")
	return err
}

func (t *Transport) Close(ctx context.Context) error {
	t.writeMu.Lock()
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		t.writeMu.Unlock()
		return nil
	}
	t.closed = true
	t.connected = false
	stdin := t.stdin
	t.stdin = nil
	cmd := t.cmd
	t.mu.Unlock()
	if stdin != nil {
		_, _ = io.WriteString(stdin, "quit\n")
		_ = stdin.Close()
	}
	t.writeMu.Unlock()

	if cmd != nil && cmd.Process != nil {
		timer := time.NewTimer(winRTCloseTimeout)
		select {
		case <-t.done:
		case <-timer.C:
			_ = cmd.Process.Kill()
		case <-ctx.Done():
			_ = cmd.Process.Kill()
		}
		timer.Stop()
	}
	t.signalDisconnected()
	return nil
}

func findPowerShell() (string, error) {
	if p, err := exec.LookPath("powershell.exe"); err == nil {
		return p, nil
	}
	if p, err := exec.LookPath("powershell"); err == nil {
		return p, nil
	}
	return "", oeerrors.New("powershell.exe not found (required for Windows WinRT BLE GATT)")
}

type winRTDeviceInfo struct {
	Address   string `json:"address"`
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
	Paired    bool   `json:"paired"`
}

func runWinRTList(ctx context.Context) ([]winRTDeviceInfo, error) {
	psBin, err := findPowerShell()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, psBin,
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-Command", winrtBridgeScript,
		"-Mode", "list",
	)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var resp struct {
		Type    string            `json:"type"`
		Devices []winRTDeviceInfo `json:"devices"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, err
	}
	return resp.Devices, nil
}
