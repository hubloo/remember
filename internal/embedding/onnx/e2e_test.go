package onnx

import (
	"context"
	"flag"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/download"
	"github.com/hubloo/remember/internal/download/https"
	"github.com/hubloo/remember/internal/embedding/embeddingtest"
	"github.com/hubloo/remember/pkg/kit/config"
)

var (
	e2e        = flag.Bool("e2e", false, "check bge-m3 end to end, fetching it into REMEMBER_TEST_DOWNLOADS first")
	e2eThreads = flag.Int("e2e.threads", 0, "the threads of the end-to-end check; 0 takes the default")
)

// e2eTexts are made-up texts whose cosines under bge-m3 PyTorch gave as e2eCosines: transformers
// 5.26, AutoModel, the vector of the first token, L2-normalized, in float32 on the CPU.
var e2eTexts = []string{
	"The server downloads the embedding model in the background and starts at once.",
	"Le serveur télécharge le modèle d'embedding en arrière-plan et démarre tout de suite.",
	"How do I make the server start without waiting for the model download?",
	"Pour faire une bonne pâte à crêpes, il faut de la farine, des œufs et du lait.",
	"func (e *embedder) Ready() bool { return e.ready.Load() }",
	"Is the embedder ready to embed texts?",
	"東京の天気は明日晴れるでしょう。",
}

var e2eCosines = [][]float32{
	{1.0000, 0.9362, 0.7297, 0.3099, 0.6042, 0.5745, 0.3702},
	{0.9362, 1.0000, 0.7113, 0.3038, 0.6214, 0.5683, 0.3684},
	{0.7297, 0.7113, 1.0000, 0.2887, 0.4982, 0.5265, 0.3457},
	{0.3099, 0.3038, 0.2887, 1.0000, 0.3518, 0.3293, 0.3668},
	{0.6042, 0.6214, 0.4982, 0.3518, 1.0000, 0.6165, 0.3822},
	{0.5745, 0.5683, 0.5265, 0.3293, 0.6165, 1.0000, 0.3897},
	{0.3702, 0.3684, 0.3457, 0.3668, 0.3822, 0.3897, 1.0000},
}

// TestBGEM3 is the end-to-end check of the real model, run by hand: colony run embedding:e2e. It
// fetches bge-m3 and ONNX Runtime into the folder REMEMBER_TEST_DOWNLOADS names, the first time
// (2.5 GB), loads them as the server does, compares the cosines of e2eTexts with those of
// PyTorch, and logs the time to get ready, the speed and the memory.
func TestBGEM3(t *testing.T) {
	if !*e2e {
		t.Skip("skipped: the end-to-end check of bge-m3 runs with -e2e (colony run embedding:e2e)")
	}
	cfg, err := config.Load[testConfig]()
	require.NoError(t, err)
	require.NotEmpty(t, cfg.Downloads, "REMEMBER_TEST_DOWNLOADS names the downloads folder to fetch bge-m3 into")
	log := zerolog.New(zerolog.ConsoleWriter{Out: zerolog.NewTestWriter(t), NoColor: true})
	lc := fxtest.NewLifecycle(t)
	downloads, err := https.NewDownloads(download.Folder(cfg.Downloads), log, https.Options{})
	require.NoError(t, err)
	f := NewFactory(lc, downloads, log)
	e, err := f.New(provider(t, fmt.Sprintf("threads: %d", *e2eThreads)), "bge-m3")
	require.NoError(t, err)

	start := time.Now()
	lc.RequireStart()
	defer lc.RequireStop()
	ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
	defer cancel()
	require.NoError(t, e.Wait(ctx))
	t.Logf("ready in %s, on %d threads", time.Since(start).Round(time.Millisecond), e.(*embedder).threads) //nolint:forcetypeassert // the embedder of this package

	vectors, err := e.EmbedDocuments(t.Context(), e2eTexts)
	require.NoError(t, err)
	for i := range e2eTexts {
		row := make([]string, len(e2eTexts))
		for j := range e2eTexts {
			cosine := embeddingtest.Cosine(vectors[i], vectors[j])
			row[j] = fmt.Sprintf("%.4f", cosine)
			assert.InDelta(t, e2eCosines[i][j], cosine, 2e-3, "texts %d and %d", i, j)
		}
		t.Logf("cosines of text %d: %s", i, strings.Join(row, " "))
	}

	journal := make([]string, 64)
	tokens := 0
	for i := range journal {
		journal[i] = strings.Repeat(e2eTexts[i%len(e2eTexts)]+" ", 1+i%8)
		tokens += len(e.(*embedder).encoder.encode(journal[i], 256)) //nolint:forcetypeassert // the embedder of this package
	}
	start = time.Now()
	_, err = e.EmbedDocuments(t.Context(), journal)
	require.NoError(t, err)
	took := time.Since(start)
	t.Logf("%d texts of %d tokens on average in %s: %s a text", len(journal), tokens/len(journal), took.Round(time.Millisecond), (took / time.Duration(len(journal))).Round(time.Millisecond))

	var usage syscall.Rusage
	require.NoError(t, syscall.Getrusage(syscall.RUSAGE_SELF, &usage))
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	// On macOS, the peak resident memory comes in bytes.
	t.Logf("peak resident memory %d MB, Go heap %d MB", usage.Maxrss>>20, mem.HeapAlloc>>20)
}
