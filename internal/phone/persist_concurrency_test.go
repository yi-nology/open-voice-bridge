package phone

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// readPersistedNames reads the device names currently on disk.
func readPersistedNames(t *testing.T, path string) map[string]bool {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read persisted devices: %v", err)
	}
	var items []persistedDevice
	if err := json.Unmarshal(raw, &items); err != nil {
		t.Fatalf("parse persisted devices: %v", err)
	}
	names := map[string]bool{}
	for _, item := range items {
		names[item.Name] = true
	}
	return names
}

// persistGateForTest parks the first persistFlush that reaches the gate until
// the test releases it, and lets later flushes through untouched. Deterministic
// ordering — no sleeps.
func persistGateForTest(t *testing.T) (entered <-chan struct{}, release func()) {
	t.Helper()
	var mu sync.Mutex
	first := true
	enteredCh := make(chan struct{})
	releaseCh := make(chan struct{})
	var once sync.Once
	original := persistGate
	t.Cleanup(func() { persistGate = original })
	persistGate = func() {
		mu.Lock()
		isFirst := first
		first = false
		mu.Unlock()
		if isFirst {
			close(enteredCh)
			<-releaseCh
		}
	}
	return enteredCh, func() { once.Do(func() { close(releaseCh) }) }
}

// TestConcurrentPersistWritesLatestState (#44): a flush must land the newest
// committed device set, never a snapshot its caller captured before another
// writer committed. Interleaving: Pair A changes memory and is parked before
// persistMu; Pair B commits and flushes both devices; A is released and must
// still write A+B (the old code flushed A's stale snapshot and dropped B, so
// B's token vanished from disk and reappeared as missing after restart).
func TestConcurrentPersistWritesLatestState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "phone_tokens.json")
	store, err := NewStore(path, DefaultConfig())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	enteredA, releaseA := persistGateForTest(t)

	codeA, _ := store.GeneratePairCode()
	doneA := make(chan error, 1)
	go func() {
		_, _, err := store.Pair(codeA, "A", "")
		doneA <- err
	}()
	<-enteredA

	codeB, _ := store.GeneratePairCode()
	_, _, errB := store.Pair(codeB, "B", "")
	releaseA()
	errA := <-doneA
	if errB != nil {
		t.Fatalf("pair B: %v", errB)
	}
	if errA != nil {
		t.Fatalf("pair A: %v", errA)
	}

	names := readPersistedNames(t, path)
	if len(names) != 2 || !names["A"] || !names["B"] {
		t.Fatalf("persisted devices = %v, want both A and B (stale snapshot rolled the disk back)", names)
	}
	if got := len(store.ListDevices()); got != 2 {
		t.Fatalf("in-memory devices = %d, want 2", got)
	}
}

// TestStaleFlushDoesNotResurrectRevokedDevice (#44): a Rename parked outside
// persistMu must not put a device back on disk after a concurrent Revoke has
// already persisted its removal (the old code flushed the pre-revoke snapshot,
// resurrecting the device and its long-lived token on the next restart).
func TestStaleFlushDoesNotResurrectRevokedDevice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "phone_tokens.json")
	store, err := NewStore(path, DefaultConfig())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	code, _ := store.GeneratePairCode()
	deviceID, _, err := store.Pair(code, "Old", "")
	if err != nil {
		t.Fatalf("pair: %v", err)
	}

	enteredRename, releaseRename := persistGateForTest(t)
	doneRename := make(chan error, 1)
	go func() {
		doneRename <- store.Rename(deviceID, "Renamed")
	}()
	<-enteredRename

	revokeErr := store.Revoke(deviceID)
	releaseRename()
	renameErr := <-doneRename
	if revokeErr != nil {
		t.Fatalf("revoke: %v", revokeErr)
	}
	if renameErr != nil {
		t.Fatalf("rename: %v", renameErr)
	}

	if names := readPersistedNames(t, path); len(names) != 0 {
		t.Fatalf("persisted devices = %v, want none (revoked device was resurrected by a stale flush)", names)
	}
	if got := store.ListDevices(); len(got) != 0 {
		t.Fatalf("in-memory devices = %+v, want none", got)
	}
}
