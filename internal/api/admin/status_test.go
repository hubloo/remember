package admin_test

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/api/apitest"
	"github.com/hubloo/remember/internal/download"
	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/embedding/embeddingtest"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

func TestGetStatusAnswersTheFetchesOfAnEmbedderGettingReady(t *testing.T) {
	fetches := download.NewFetches()
	fetches.Report(download.Progress{Path: "runtime.zip", Done: 5, Total: 10})
	fetches.Report(download.Progress{Path: "bge-m3/model.onnx", Done: 1, Total: 4})
	f := newFixture(t, fx.Supply(fetches))

	rec := f.Do(apitest.Owner, http.MethodGet, "/v1/admin/status", nil)

	answer := &rememberv1.GetStatusResponse{}
	apitest.Read(t, rec, answer)
	e := answer.GetEmbedder()
	assert.Equal(t, "bge-m3", e.GetModel())
	assert.False(t, e.GetReady())
	assert.Empty(t, e.GetError())
	assert.Nil(t, e.GetRetryAt())
	require.Len(t, e.GetDownloads(), 2)
	assert.Equal(t, "bge-m3/model.onnx", e.GetDownloads()[0].GetPath())
	assert.Equal(t, int64(1), e.GetDownloads()[0].GetDoneBytes())
	assert.Equal(t, int64(4), e.GetDownloads()[0].GetTotalBytes())
}

func TestGetStatusAnswersAnEmbedderReadyWithoutFetches(t *testing.T) {
	f := newFixture(t)
	f.embedder.MakeReady()

	rec := f.Do(apitest.Owner, http.MethodGet, "/v1/admin/status", nil)

	answer := &rememberv1.GetStatusResponse{}
	apitest.Read(t, rec, answer)
	assert.True(t, answer.GetEmbedder().GetReady())
	assert.Empty(t, answer.GetEmbedder().GetDownloads())
}

// retrying is an embedder that failed, and tries again at a time.
type retrying struct {
	*embeddingtest.Fake
	retry time.Time
}

func (r retrying) State() embedding.State {
	return embedding.State{Err: errors.New("no route to host"), Retry: r.retry}
}

func TestGetStatusAnswersWhyTheEmbedderIsNotReadyAndWhenItTriesAgain(t *testing.T) {
	retry := time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)
	f := newFixture(t, fx.Decorate(func(e embedding.Embedder) embedding.Embedder {
		return retrying{Fake: e.(*embeddingtest.Fake), retry: retry}
	}))

	rec := f.Do(apitest.Owner, http.MethodGet, "/v1/admin/status", nil)

	answer := &rememberv1.GetStatusResponse{}
	apitest.Read(t, rec, answer)
	assert.False(t, answer.GetEmbedder().GetReady())
	assert.Equal(t, "no route to host", answer.GetEmbedder().GetError())
	assert.Equal(t, retry, answer.GetEmbedder().GetRetryAt().AsTime())
}

func TestGetStatusAnswersNoErrorForAnEmbedderTheServerStops(t *testing.T) {
	f := newFixture(t)
	f.embedder.Fail(fmt.Errorf("%w: bge-m3 is stopped", embedding.ErrNotReady))

	rec := f.Do(apitest.Owner, http.MethodGet, "/v1/admin/status", nil)

	answer := &rememberv1.GetStatusResponse{}
	apitest.Read(t, rec, answer)
	assert.False(t, answer.GetEmbedder().GetReady())
	assert.Empty(t, answer.GetEmbedder().GetError(), "a server that restarts gets its embedder ready again")
}
