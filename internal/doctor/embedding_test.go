package doctor_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/hubloo/remember/internal/doctor"
	"github.com/hubloo/remember/internal/doctor/mocks"
	"github.com/hubloo/remember/internal/download"
)

// verifying is an embedder of type onnx whose Verify of bge-m3 answers err.
func verifying(t *testing.T, err error) *mocks.Embedder {
	t.Helper()
	e := mocks.NewEmbedder(t)
	e.EXPECT().Type().Return("onnx").Maybe()
	e.EXPECT().Verify(mock.Anything, "bge-m3").Return(err).Maybe()
	return e
}

func TestEmbeddingCheckPassesAModelInPlace(t *testing.T) {
	t.Parallel()
	check := doctor.NewEmbeddingCheck(newHome(t), verifying(t, nil), "bge-m3")

	result := check.Run(t.Context())

	assert.Equal(t, "embedding", check.Name())
	assert.Equal(t, doctor.OK("the embedding model bge-m3 is downloaded, as its pins say"), result)
}

func TestEmbeddingCheckWarnsOfAModelNotDownloadedYet(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	err := fmt.Errorf("verify bge-m3/model.onnx_data: %w", download.ErrAbsent)

	result := doctor.NewEmbeddingCheck(home, verifying(t, err), "bge-m3").Run(t.Context())

	assert.Equal(t, doctor.Warn("the embedding model bge-m3 is not all downloaded yet (verify bge-m3/model.onnx_data: DOWNLOAD_ABSENT): "+
		"the search uses the words alone until it is",
		"keep the server running: it fetches the model once, from its start, and its log says how far it is: "+home.ServerLog()), result)
}

func TestEmbeddingCheckFailsAFileThatDiffersFromItsPin(t *testing.T) {
	t.Parallel()
	err := fmt.Errorf("verify bge-m3/model.onnx: %w: 3 bytes, not 724923", download.ErrChecksum)

	result := doctor.NewEmbeddingCheck(newHome(t), verifying(t, err), "bge-m3").Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Contains(t, result.Finding, "differs from its pin: verify bge-m3/model.onnx: CHECKSUM_MISMATCH")
	assert.Contains(t, result.Fix, "remember install")
}

func TestEmbeddingCheckFailsAModelThatCannotRunHere(t *testing.T) {
	t.Parallel()
	home := newHome(t)

	result := doctor.NewEmbeddingCheck(home, verifying(t, errors.New("UNSUPPORTED_PLATFORM")), "bge-m3").Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "the embedding model bge-m3 cannot run here: UNSUPPORTED_PLATFORM", result.Finding)
	assert.Contains(t, result.Fix, home.ConfigFile())
}
