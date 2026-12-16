//go:build !linux && !darwin && !windows

package paste

import "context"

func injectBackend(ctx context.Context, text, backend string) error { return ErrUnsupported }
