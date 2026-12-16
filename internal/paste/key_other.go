//go:build !linux && !darwin && !windows

package paste

import "context"

func sendKey(ctx context.Context, combo string) error { return ErrUnsupported }
