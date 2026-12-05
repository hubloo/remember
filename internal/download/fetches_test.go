package download_test

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/download"
)

func TestFetchesKeepTheFetchesRunningByPath(t *testing.T) {
	f := download.NewFetches()

	f.Report(download.Progress{Path: "runtime.zip", Done: 10, Total: 40})
	f.Report(download.Progress{Path: "bge-m3/model.onnx", Done: 0, Total: 100})
	f.Report(download.Progress{Path: "bge-m3/model.onnx", Done: 60, Total: 100})

	assert.Equal(t, []download.Progress{
		{Path: "bge-m3/model.onnx", Done: 60, Total: 100},
		{Path: "runtime.zip", Done: 10, Total: 40},
	}, f.Running())
	f.End("runtime.zip")
	f.End("never.started")
	assert.Equal(t, []download.Progress{{Path: "bge-m3/model.onnx", Done: 60, Total: 100}}, f.Running())
}

func TestFetchesAreSafeForConcurrentUse(t *testing.T) {
	f := download.NewFetches()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			f.Report(download.Progress{Path: "model", Done: int64(i), Total: 8})
			_ = f.Running()
		})
	}
	wg.Wait()

	assert.Len(t, f.Running(), 1)
}

func TestNilFetchesKeepNothing(t *testing.T) {
	var f *download.Fetches

	f.Report(download.Progress{Path: "model", Done: 1, Total: 2})
	f.End("model")

	assert.Empty(t, f.Running())
}
