// Package app assembles the modules of the server from its configuration and serves it
// (remember serve), and holds the commands of the server: its install with the session of its
// account, the keys of its providers, and its administration over its socket.
package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog"
	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"

	"github.com/hubloo/remember/internal/api"
	apiadmin "github.com/hubloo/remember/internal/api/admin"
	apicredentials "github.com/hubloo/remember/internal/api/credentials"
	apimemory "github.com/hubloo/remember/internal/api/memory"
	apipairing "github.com/hubloo/remember/internal/api/pairing"
	apiproject "github.com/hubloo/remember/internal/api/project"
	apirecall "github.com/hubloo/remember/internal/api/recall"
	apirecap "github.com/hubloo/remember/internal/api/recap"
	apiturn "github.com/hubloo/remember/internal/api/turn"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/credential"
	credentialdns "github.com/hubloo/remember/internal/credential/dns"
	credentialsqlite "github.com/hubloo/remember/internal/credential/sqlite"
	"github.com/hubloo/remember/internal/database/sqlite"
	"github.com/hubloo/remember/internal/download"
	"github.com/hubloo/remember/internal/download/https"
	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/embedding/onnx"
	"github.com/hubloo/remember/internal/jobs"
	jobssqlite "github.com/hubloo/remember/internal/jobs/sqlite"
	"github.com/hubloo/remember/internal/journal"
	journalsqlite "github.com/hubloo/remember/internal/journal/sqlite"
	keystorefile "github.com/hubloo/remember/internal/keystore/file"
	"github.com/hubloo/remember/internal/knowledge"
	knowledgesqlite "github.com/hubloo/remember/internal/knowledge/sqlite"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/model/claudecode"
	"github.com/hubloo/remember/internal/person"
	personsqlite "github.com/hubloo/remember/internal/person/sqlite"
	"github.com/hubloo/remember/internal/recall"
	"github.com/hubloo/remember/internal/recap"
	"github.com/hubloo/remember/internal/records"
	searchsqlite "github.com/hubloo/remember/internal/search/sqlite"
	"github.com/hubloo/remember/internal/secret/sealed"
	"github.com/hubloo/remember/internal/session"
	sessionsqlite "github.com/hubloo/remember/internal/session/sqlite"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/internal/transport/mtls"
	"github.com/hubloo/remember/internal/transport/unixsocket"
)

var (
	// ErrServerFailed is returned by Run when a module stopped the server because it failed.
	ErrServerFailed = errors.New("SERVER_FAILED")
	// ErrCannotRun is returned by Run for a configuration its modules refuse before anything
	// starts, such as a type of provider no implementation registered.
	ErrCannotRun = errors.New("CANNOT_RUN")
)

const (
	// startTimeout bounds the start of the server, the migration of its database included.
	startTimeout = time.Minute
	// stopTimeout bounds the stop of the server: the listeners let the requests running end
	// within a bound of their own, then the other modules stop, the database last.
	stopTimeout = 30 * time.Second
)

// startedMessage is the line of the log of a server whose every module started: it serves, and
// remember install reads it.
const startedMessage = "started"

// Modules are the modules of the server, wired around its configuration and its logger.
func Modules(cfg config.Server, log zerolog.Logger) fx.Option {
	return fx.Options(
		fx.WithLogger(func() fxevent.Logger { return fxevent.NopLogger }),
		fx.StartTimeout(startTimeout),
		fx.StopTimeout(stopTimeout),
		fx.Supply(cfg, cfg.Home, cfg.Log, cfg.Providers, cfg.Models, cfg.Embedding, cfg.Network, log),
		fx.Provide(newLock, paths, newOwner, newEmbedder, download.NewFetches),
		// Every module that calls a model calls it bounded, the work in the background never
		// holding the last call of a model, which the recall and remember keep.
		jobs.BoundModels,
		endsFollowTheJournal,
		sqlite.Module,
		storesqlite.Module,
		sealed.Module,
		credential.Module,
		credentialsqlite.Module,
		credentialdns.Module,
		person.Module,
		personsqlite.Module,
		records.Module,
		jobs.Module,
		jobssqlite.Module,
		searchsqlite.Module,
		recall.Module,
		session.Module,
		sessionsqlite.Module,
		journal.Module,
		journalsqlite.Module,
		knowledge.Module,
		knowledgesqlite.Module,
		recap.Module,
		model.Module,
		claudecode.Module,
		embedding.Module,
		onnx.Module,
		https.Module,
		// The embedder gets its model ready from the start, and a configuration of the models or of
		// the embedder the registries refuse stops the start.
		fx.Invoke(func(embedding.Embedder, model.Registry) {}),
		api.Module,
		apiadmin.Module,
		apipairing.Module,
		apirecall.Module,
		apiturn.Module,
		apimemory.Module,
		apirecap.Module,
		apiproject.Module,
		apicredentials.Module,
		unixsocket.Module,
		network(cfg.Network),
		transport.Module,
	)
}

// places are the paths of the home folder each module keeps its part in, given by the Lock, so
// that every module that keeps something there starts after the server holds the folder.
type places struct {
	fx.Out

	Database  sqlite.Path
	Secrets   sealed.Paths
	Socket    unixsocket.Config
	Downloads download.Folder
}

func paths(l Lock) places {
	home := l.Home()
	return places{
		Database:  sqlite.Path(home.Database()),
		Secrets:   sealed.Paths{Key: home.ServerKey(), Secrets: home.Secrets()},
		Socket:    unixsocket.Config{Path: home.Socket()},
		Downloads: download.Folder(home.Downloads()),
	}
}

// newEmbedder returns the embedder of the configuration, made by the implementation of the type
// of its provider. It gets its model ready in the background once the server starts.
func newEmbedder(registry embedding.Registry, providers config.Providers, e config.Embedding) (embedding.Embedder, error) {
	p := providers[e.Provider]
	embedder, err := registry.New(embedding.Provider{Name: e.Provider, Type: p.Type, Settings: p.Settings}, e.Model)
	if err != nil {
		return nil, fmt.Errorf("make the embedder: %w", err)
	}
	return embedder, nil
}

// network is the transport of the machines the mode of n serves them through: none while the
// network is off; in mtls, with the key of the server in its tls folder, which proves it to them.
func network(n config.Network) fx.Option {
	switch n.Mode {
	case config.NetworkOff:
		return fx.Options()
	case config.NetworkMTLS:
		return fx.Options(
			fx.Supply(mtls.Config{Address: n.Address}),
			fx.Provide(func(l Lock) keystorefile.Config { return keystorefile.Config{Dir: l.Home().TLS()} }),
			keystorefile.Module,
			mtls.Module,
		)
	case config.NetworkCloudflare:
	}
	return fx.Error(fmt.Errorf("%w: the server does not serve the network mode %s yet", config.ErrInvalidNetwork, n.Mode))
}

// Check builds the server cfg configures without starting it: a configuration the server would
// refuse at start, such as a type of provider no implementation registered, is refused before an
// install, without touching the home folder.
func Check(cfg config.Server) error {
	if err := fx.New(Modules(cfg, zerolog.Nop())).Err(); err != nil {
		return fmt.Errorf("the server would not start: %w", err)
	}
	return nil
}

// Run starts the server, serves until ctx ends or a module stops it, then stops it. A home folder
// another server holds fails with transport.ErrServerRunning, a module that stopped the server
// because it failed with ErrServerFailed. The options are added to the modules, for a test to
// replace one.
func Run(ctx context.Context, cfg config.Server, log zerolog.Logger, opts ...fx.Option) error {
	app := fx.New(Modules(cfg, log), fx.Options(opts...))
	if err := app.Err(); err != nil {
		return fmt.Errorf("the server cannot run its configuration: %w: %w", err, ErrCannotRun)
	}
	startCtx, cancelStart := context.WithTimeout(context.WithoutCancel(ctx), app.StartTimeout())
	defer cancelStart()
	if err := app.Start(startCtx); errors.Is(err, transport.ErrServerRunning) {
		// The chain of the modules that could not start says nothing to whoever ran serve twice.
		return fmt.Errorf("another remember server runs on %s: %w", cfg.Home.Dir, transport.ErrServerRunning)
	} else if err != nil {
		return fmt.Errorf("start the server: %w", err)
	}
	log.Info().Msg(startedMessage)
	var signal fx.ShutdownSignal
	select {
	case <-ctx.Done():
	case signal = <-app.Wait():
	}
	stopCtx, cancelStop := context.WithTimeout(context.WithoutCancel(ctx), app.StopTimeout())
	defer cancelStop()
	if err := app.Stop(stopCtx); err != nil {
		return fmt.Errorf("stop the server: %w", err)
	}
	if signal.ExitCode != 0 {
		return fmt.Errorf("the server stopped with the exit code %d: %w", signal.ExitCode, ErrServerFailed)
	}
	return nil
}
