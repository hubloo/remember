package files_test

import (
	"testing"

	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/capture/capturetest"
)

func TestContract(t *testing.T) {
	capturetest.RunQueue(t, func(t *testing.T) func() capture.Queue {
		dir := queueDir(t)
		return func() capture.Queue { return queueIn(dir) }
	})
}
