// Package embedding turns texts into vectors, for the semantic search of the memory: the journal
// entries, the summaries and the facts it keeps as documents, the searches of the recall as
// queries. Its implementations live in sub-packages named after their technology (onnx), each
// registering a Factory under the type of provider it serves (docs/conventions/config.md).
package embedding

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/hubloo/remember/pkg/kit/config"
)

var (
	// ErrNotReady is returned by an embedder whose model is not loaded yet: it is still being
	// downloaded or loaded, or it cannot be.
	ErrNotReady = errors.New("EMBEDDER_NOT_READY")
	// ErrUnknownType is returned for a provider whose type no implementation registered.
	ErrUnknownType = errors.New("UNKNOWN_EMBEDDER_TYPE")
	// ErrUnknownModel is returned for a model the implementation of a provider does not know.
	ErrUnknownModel = errors.New("UNKNOWN_EMBEDDING_MODEL")
)

// Embedder turns texts into vectors: float32 values of length Dimension, L2-normalized, so that
// the dot product of two vectors is their cosine. Its methods are safe for concurrent use.
type Embedder interface {
	// Model is the name of the model the vectors come from, which every vector is stored with: a
	// vector of another model is never compared with them (docs/conventions/persistence.md).
	Model() string
	// Dimension is the length of every vector.
	Dimension() int
	// Ready tells whether the embedder embeds now. An embedder starts at once and gets its model
	// ready in the background: until it is, and once the server stopped it, the embed methods
	// return ErrNotReady.
	Ready() bool
	// Wait returns nil once the embedder is ready; ErrNotReady once the server stopped it, ready
	// or not; the error that keeps it from ever being ready; or the error of ctx.
	Wait(ctx context.Context) error
	// State tells where the embedder stands, for the doctor to say what is wrong.
	State() State
	// EmbedQueries returns the vector of each search, in the order of texts.
	EmbedQueries(ctx context.Context, texts []string) ([][]float32, error)
	// EmbedDocuments returns the vector of each text the memory keeps, in the order of texts.
	EmbedDocuments(ctx context.Context, texts []string) ([][]float32, error)
}

// State is where an embedder stands.
type State struct {
	// Ready tells whether it embeds now.
	Ready bool
	// Err is why it is not ready: what failed last, or what keeps it from ever being ready; nil
	// while it gets ready the first time, and once it is.
	Err error
	// Retry is when it tries again after Err; zero when it does not.
	Retry time.Time
}

// Provider is a provider of the configuration whose type an implementation registered.
type Provider struct {
	// Name is the name the configuration gives the provider.
	Name string
	// Type is its type, which names the Factory that makes its embedders: onnx.
	Type string
	// Settings are the keys of the provider in the configuration but its type, which its Factory
	// decodes.
	Settings config.Settings
}

// DecodeSettings fills settings, a pointer to the settings of the type of p, from the
// configuration of p, refusing a key they lack; it leaves them as they are when the configuration
// gives none.
func (p Provider) DecodeSettings(settings any) error {
	if err := p.Settings.Decode(settings); err != nil {
		return fmt.Errorf("the settings of the provider %s: %w", p.Name, err)
	}
	return nil
}

// Factory makes the embedders of one type of provider.
type Factory interface {
	// Type is the type of provider it serves, as the configuration names it.
	Type() string
	// New returns the embedder of model, run by provider; ErrUnknownModel for a model it does not
	// know. The embedder gets its model ready in the background once the server starts: New is
	// called while Fx builds the server.
	New(provider Provider, model string) (Embedder, error)
}

// Registry makes the embedder of a provider with the Factory of its type.
type Registry interface {
	// New returns the embedder of model, run by provider; ErrUnknownType, naming the known types,
	// for a type no Factory serves.
	New(provider Provider, model string) (Embedder, error)
	// Types lists the types the factories serve, sorted.
	Types() []string
}

type registry struct {
	factories map[string]Factory
}

// NewRegistry returns the Registry of factories; two factories of one type are refused.
func NewRegistry(factories []Factory) (Registry, error) {
	byType := make(map[string]Factory, len(factories))
	for _, f := range factories {
		if _, ok := byType[f.Type()]; ok {
			return nil, fmt.Errorf("two embedders register the type %s", f.Type())
		}
		byType[f.Type()] = f
	}
	return &registry{factories: byType}, nil
}

func (r *registry) New(provider Provider, model string) (Embedder, error) {
	f, ok := r.factories[provider.Type]
	if !ok {
		return nil, fmt.Errorf("%w: the provider %s has the type %q; the known types are %s",
			ErrUnknownType, provider.Name, provider.Type, strings.Join(r.Types(), ", "))
	}
	e, err := f.New(provider, model)
	if err != nil {
		return nil, fmt.Errorf("the embedder of the provider %s: %w", provider.Name, err)
	}
	return e, nil
}

func (r *registry) Types() []string {
	return slices.Sorted(maps.Keys(r.factories))
}
