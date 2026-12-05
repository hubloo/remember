package doctor

import (
	"context"
	"errors"
	"fmt"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/download"
)

// embeddingCheck tells whether the server holds what its embedding model runs on: without it, the
// search uses the words alone.
type embeddingCheck struct {
	home     config.Home
	embedder Embedder
	model    string
}

// NewEmbeddingCheck returns the check that the server of home holds what embedder runs model on.
func NewEmbeddingCheck(home config.Home, embedder Embedder, model string) Check {
	return embeddingCheck{home: home, embedder: embedder, model: model}
}

func (embeddingCheck) Name() string { return "embedding" }

func (c embeddingCheck) Run(ctx context.Context) Result {
	err := c.embedder.Verify(ctx, c.model)
	switch {
	case errors.Is(err, download.ErrAbsent):
		return Warn(fmt.Sprintf("the embedding model %s is not all downloaded yet (%v): the search uses the words alone until it is", c.model, err),
			"keep the server running: it fetches the model once, from its start, and its log says how far it is: "+c.home.ServerLog())
	case errors.Is(err, download.ErrChecksum):
		return Fail(fmt.Sprintf("a file of the embedding model %s differs from its pin: %v", c.model, err),
			"restart the server: `remember install`; it fetches again a file that differs from its pin")
	case err != nil:
		return Fail(fmt.Sprintf("the embedding model %s cannot run here: %v", c.model, err),
			"embed with another model or provider in "+c.home.ConfigFile()+"; the log of the server says more: "+c.home.ServerLog())
	}
	return OK(fmt.Sprintf("the embedding model %s is downloaded, as its pins say", c.model))
}
