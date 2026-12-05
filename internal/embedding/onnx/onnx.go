package onnx

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/download"
	"github.com/hubloo/remember/internal/embedding"
)

// Type is the type of the providers this package serves.
const Type = "onnx"

// ErrUnsupportedPlatform is the error of an embedder on a platform without a runtime pinned.
var ErrUnsupportedPlatform = errors.New("UNSUPPORTED_PLATFORM")

// Settings are those of a provider of type onnx in the configuration.
type Settings struct {
	// Threads is how many threads embed one batch; 0 takes DefaultThreads.
	Threads int `yaml:"threads"`
}

// DefaultThreads is how many threads embed one batch by default: half the cores of the machine,
// at most 4. More barely go faster, measured on Apple silicon (53 ms a text on 4, 48 to 54 on 8),
// and the cores they would take belong to the agents the machine runs.
func DefaultThreads() int {
	return max(1, min(4, runtime.NumCPU()/2))
}

type factory struct {
	lc        fx.Lifecycle
	downloads download.Downloads
	log       zerolog.Logger
	// platform is GOOS/GOARCH, which names the runtime.
	platform string
	open     opener
	after    func(time.Duration) <-chan time.Time
}

// NewFactory returns the Factory of the embedders of type onnx: each fetches its model and
// ONNX Runtime with downloads, and gets them ready in the background once fx starts.
func NewFactory(lc fx.Lifecycle, downloads download.Downloads, log zerolog.Logger) embedding.Factory {
	return &factory{
		lc: lc, downloads: downloads, log: log,
		platform: runtime.GOOS + "/" + runtime.GOARCH, open: open, after: time.After,
	}
}

func (f *factory) Type() string { return Type }

func (f *factory) New(provider embedding.Provider, name string) (embedding.Embedder, error) {
	var settings Settings
	if err := provider.DecodeSettings(&settings); err != nil {
		return nil, err //nolint:wrapcheck // the error of the registry names the provider
	}
	if settings.Threads < 0 {
		return nil, fmt.Errorf("the provider %s asks for %d threads", provider.Name, settings.Threads)
	}
	if settings.Threads == 0 {
		settings.Threads = DefaultThreads()
	}
	m, ok := models[name]
	if !ok {
		return nil, fmt.Errorf("%w: %q; onnx runs %s", embedding.ErrUnknownModel, name, strings.Join(modelNames(), ", "))
	}
	return f.embedder(provider.Name, m, settings.Threads), nil
}

// embedder returns the embedder of m for the provider named provider, started and stopped with
// the server.
func (f *factory) embedder(provider string, m model, threads int) *embedder {
	e := &embedder{
		model: m, threads: threads, downloads: f.downloads, open: f.open, after: f.after,
		log:   f.log.With().Str("provider", provider).Logger(),
		ready: make(chan struct{}), failed: make(chan struct{}), stopped: make(chan struct{}),
	}
	var ok bool
	if e.runtime, ok = runtimes[f.platform]; !ok {
		e.unsupported = fmt.Errorf("%w: ONNX Runtime is pinned for %s, not %s", ErrUnsupportedPlatform, strings.Join(platforms(), ", "), f.platform)
	}
	f.lc.Append(fx.Hook{OnStart: e.start, OnStop: e.close})
	return e
}
