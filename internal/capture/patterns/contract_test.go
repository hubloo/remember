package patterns_test

import (
	"testing"

	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/capture/capturetest"
	"github.com/hubloo/remember/internal/capture/patterns"
)

func TestContract(t *testing.T) {
	capturetest.RunSecretFilter(t, func(*testing.T) capture.SecretFilter { return patterns.New() })
}
