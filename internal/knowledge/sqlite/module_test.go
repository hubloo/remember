package sqlite_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/knowledge/sqlite"
	"github.com/hubloo/remember/internal/store"
)

func TestTheModuleProvidesTheRepositoriesBoundToAUnitOfWork(t *testing.T) {
	var got struct {
		fx.In

		Facts    store.Repository[knowledge.Facts]
		Drafts   store.Repository[knowledge.Drafts]
		Rewrites store.Repository[knowledge.Rewrites]
	}

	fxtest.New(t, sqlite.Module, fx.Populate(&got)).RequireStart().RequireStop()

	assert.NotNil(t, got.Facts)
	assert.NotNil(t, got.Drafts)
	assert.NotNil(t, got.Rewrites)
}
