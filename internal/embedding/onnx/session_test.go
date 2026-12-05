package onnx

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tinyGraph is the model of the tests of the binding (testdata/tiny.py).
const tinyGraph = "testdata/tiny.onnx"

// runtimeLibrary returns the library of ONNX Runtime pinned for this platform, from the
// downloads folder of the tests; it skips the test when there is none.
func runtimeLibrary(t *testing.T) string {
	t.Helper()
	a, ok := runtimes[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		t.Skipf("skipped: no ONNX Runtime is pinned for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	return cached(t, a)
}

func TestSessionRunsTheTinyModel(t *testing.T) {
	s, err := openSession(runtimeLibrary(t), RuntimeVersion, tinyGraph, 2, "sentence_embedding")
	require.NoError(t, err)
	defer s.close()

	// Two texts padded to six tokens; what tiny.onnx gives them, as ONNX Runtime for Python
	// computes it.
	vectors, err := s.run(
		[]int64{0, 5, 70, 2, 1, 1, 0, 9, 2, 1, 1, 1},
		[]int64{1, 1, 1, 1, 0, 0, 1, 1, 1, 0, 0, 0},
		2, 6,
	)
	require.NoError(t, err)
	want := [][]float32{
		{-0.5408696, -0.19982453, -0.17494312, 0.445948, 0.03223906, -0.22432575, -0.28965628, -0.524454},
		{0.11075553, 0.13797717, 0.22417326, 0.6466531, -0.09067395, -0.19970316, 0.36412764, -0.6650172},
	}
	require.Len(t, vectors, len(want))
	for r := range want {
		assert.InDeltaSlice(t, want[r], vectors[r], 1e-6, "text %d", r)
	}
}

func TestSessionRefusesATensorOfAnotherShape(t *testing.T) {
	s, err := openSession(runtimeLibrary(t), RuntimeVersion, tinyGraph, 1, "sentence_embedding")
	require.NoError(t, err)
	defer s.close()

	_, err = s.run([]int64{0, 5, 2}, []int64{1, 1, 1}, 2, 6)
	require.Error(t, err)
}

func TestOpenSessionRefusesAModelOfAnotherKind(t *testing.T) {
	library := runtimeLibrary(t)
	_, err := openSession(library, RuntimeVersion, tinyGraph, 1, "embedding")
	require.ErrorContains(t, err, "not input_ids and attention_mask, giving embedding")
	_, err = openSession(library, RuntimeVersion, filepath.Join(t.TempDir(), "missing.onnx"), 1, "sentence_embedding")
	require.ErrorContains(t, err, "open the model")
}

func TestOpenSessionRefusesARuntimeOfAnotherVersion(t *testing.T) {
	library := runtimeLibrary(t)
	_, err := openSession(library, "1.0.0", tinyGraph, 1, "sentence_embedding")
	require.ErrorIs(t, err, errRuntimeVersion)
	assert.Contains(t, err.Error(), "is ONNX Runtime "+RuntimeVersion+", not 1.0.0")
}

func TestCheckVersion(t *testing.T) {
	require.NoError(t, checkVersion("lib.dylib", "1.32.0", "1.32.0"))
	require.ErrorIs(t, checkVersion("lib.dylib", "1.31.0", "1.32.0"), errRuntimeVersion)
}

func TestOpenSessionFailsWithoutTheLibrary(t *testing.T) {
	_, err := openSession(filepath.Join(t.TempDir(), "libonnxruntime.dylib"), RuntimeVersion, tinyGraph, 1, "sentence_embedding")
	require.ErrorContains(t, err, "load ONNX Runtime")
}
