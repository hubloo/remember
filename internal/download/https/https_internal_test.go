package https

import (
	"net/http"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStartsAt(t *testing.T) {
	assert.Equal(t, int64(100), startsAt("bytes 100-199/200"))
	assert.Equal(t, int64(-1), startsAt(""))
	assert.Equal(t, int64(-1), startsAt("items 100-199/200"))
	assert.Equal(t, int64(-1), startsAt("bytes 100"))
	assert.Equal(t, int64(-1), startsAt("bytes x-199/200"))
}

func TestDefaults(t *testing.T) {
	got, err := NewDownloads("/downloads/", zerolog.Nop(), Options{})
	require.NoError(t, err)
	d := got.(*downloads) //nolint:forcetypeassert // the Downloads of this package
	assert.Equal(t, "/downloads", d.folder)
	assert.Equal(t, DefaultStall, d.stall)
	assert.NotNil(t, d.client.CheckRedirect)
	transport, ok := d.client.Transport.(*http.Transport)
	require.True(t, ok)
	assert.Nil(t, transport.Proxy)
	assert.Positive(t, transport.ResponseHeaderTimeout)
}
