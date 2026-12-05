package capture_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/capture"
)

func TestMarkerNamesTheFamilyAlone(t *testing.T) {
	assert.Equal(t, "[redacted github token]", capture.Marker("github token"))
}
