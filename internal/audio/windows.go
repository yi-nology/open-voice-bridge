//go:build windows

package audio

import "context"

// Windows needs an AudioServerPlugin/VB-CABLE driver only if third-party apps
// consume a virtual mic directly. xiaoyao feeds decoded ATVV PCM directly into
// its ASR chain, so no virtual audio cable is required for dictation (same
// model as macOS darwin.go).
type directSink struct{}

func newSink(cfg Config) (Sink, error) { return directSink{}, nil }

func (directSink) Start(ctx context.Context) error { return nil }
func (directSink) Write(samples []int16) error     { return nil }
func (directSink) Close(ctx context.Context) error { return nil }
func (directSink) Name() string                    { return "wasapi-direct" }
func (directSink) Healthy() bool                   { return false }
