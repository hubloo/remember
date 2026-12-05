package patterns_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/capture/patterns"
)

func TestModuleProvidesTheSecretFilter(t *testing.T) {
	var filter capture.SecretFilter
	fxtest.New(t, fx.NopLogger, patterns.Module, fx.Populate(&filter)).RequireStart().RequireStop()

	assert.Equal(t, capture.Marker("github token"), filter.Redact("ghp_"+"a1B2a1B2a1B2a1B2a1B2a1B2a1B2a1B2a1B2"))
}
