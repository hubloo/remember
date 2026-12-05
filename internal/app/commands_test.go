package app_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/app"
)

func TestCommandsAreTheCommandsOfTheServer(t *testing.T) {
	var names []string
	for _, cmd := range app.Commands() {
		names = append(names, cmd.Name())
	}

	assert.Equal(t, []string{"serve"}, names)
}
