//go:build !windows

package freefall

import "os"

var interruptSignal os.Signal = os.Interrupt
