package files_test

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/capture/files"
	"github.com/hubloo/remember/internal/config"
)

func TestModuleProvidesTheQueuesOfTheHomeFolder(t *testing.T) {
	home := config.Home{Dir: t.TempDir()}
	var q capture.Queue
	fxtest.New(t, fx.NopLogger, fx.Supply(home, zerolog.Nop()), files.Module, fx.Populate(&q)).RequireStart().RequireStop()
	appendAll(t, q, "record")

	assert.Equal(t, []string{"record"}, pending(t, queueIn(home.Queue())))
}
