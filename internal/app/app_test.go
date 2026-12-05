package app_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/app"
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/download"
	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// started runs the server of cfg until the test ends, and waits for every module of it to start.
// It returns the stop of the server, which returns the end of Run.
func started(t *testing.T, cfg config.Server, opts ...fx.Option) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	ready := make(chan struct{})
	opts = append(opts, fakes(), fx.Invoke(func(lc fx.Lifecycle) {
		// The hook of the last module: every other one started before it.
		lc.Append(fx.StartHook(func() { close(ready) }))
	}))
	go func() { done <- app.Run(ctx, cfg, zerolog.Nop(), opts...) }()
	select {
	case <-ready:
	case err := <-done:
		cancel()
		t.Fatalf("the server did not start: %v", err)
	case <-time.After(30 * time.Second):
		cancel()
		t.Fatal("the server did not start")
	}
	stopped := false
	stop = func() error {
		if stopped {
			return nil
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(30 * time.Second):
			return errors.New("the server did not stop")
		}
	}
	t.Cleanup(func() { _ = stop() })
	return stop
}

func TestRunServesTheSocketUntilItsContextEnds(t *testing.T) {
	home := home(t)
	stop := started(t, serverConfig(t))

	assert.Contains(t, get(t, home), `"api_versions":["v1"]`, "the owner is served at once")
	require.NoError(t, stop())

	assert.NoFileExists(t, home.Socket(), "the socket goes with the server")
	assert.FileExists(t, home.Database(), "the database lives in the home folder")
	info, err := os.Stat(home.Dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm(), "the home folder is its owner's alone")
}

func TestRunRefusesASecondServerOnTheSameHome(t *testing.T) {
	home(t)
	cfg := serverConfig(t)
	started(t, cfg)

	err := app.Run(t.Context(), cfg, zerolog.Nop(), fakes())

	require.ErrorIs(t, err, transport.ErrServerRunning)
	assert.Contains(t, err.Error(), cfg.Home.Dir)
}

func TestRunLetsGoOfTheHomeAsItStops(t *testing.T) {
	home := home(t)
	cfg := serverConfig(t)
	require.NoError(t, started(t, cfg)())

	started(t, cfg)

	assert.Contains(t, get(t, home), "api_versions", "a server starts again once the first stopped, its owner kept")
}

func TestRunStopsWhenAModuleFails(t *testing.T) {
	home(t)
	failing := fx.Invoke(func(lc fx.Lifecycle, shutdowner fx.Shutdowner) {
		lc.Append(fx.StartHook(func() error { return shutdowner.Shutdown(fx.ExitCode(1)) }))
	})

	err := app.Run(t.Context(), serverConfig(t), zerolog.Nop(), fakes(), failing)

	require.ErrorIs(t, err, app.ErrServerFailed)
}

func TestRunFailsAStartAModuleRefuses(t *testing.T) {
	home(t)
	broken := fx.Invoke(func(lc fx.Lifecycle) {
		lc.Append(fx.StartHook(func() error { return errors.New("broken") }))
	})

	err := app.Run(t.Context(), serverConfig(t), zerolog.Nop(), fakes(), broken)

	require.ErrorContains(t, err, "broken")
	assert.NotErrorIs(t, err, transport.ErrServerRunning)
}

func TestRunServesTheMachinesInMTLS(t *testing.T) {
	home := home(t)
	cfg := serverConfig(t)
	cfg.Network = config.Network{Mode: config.NetworkMTLS, Address: "127.0.0.1:0", PublicURL: "https://memory.example.com"}
	var network transport.Network
	started(t, cfg, fx.Populate(&network))

	fingerprint, err := network.Fingerprint(t.Context())

	require.NoError(t, err)
	assert.NotEmpty(t, fingerprint)
	assert.DirExists(t, home.TLS(), "the key of the server lives in its tls folder")
}

func TestRunMakesTheEmbedderOfTheConfiguration(t *testing.T) {
	home(t)
	cfg := serverConfig(t)
	var embedder embedding.Embedder
	app := fxNew(t, cfg, fx.Populate(&embedder))

	require.NoError(t, app.Err())
	assert.Equal(t, "bge-m3", embedder.Model())
	assert.False(t, embedder.Ready(), "it gets ready once the server starts")
}

// fxNew builds the server of cfg without starting it.
func fxNew(t *testing.T, cfg config.Server, opts ...fx.Option) *fx.App {
	t.Helper()
	return fx.New(app.Modules(cfg, zerolog.Nop()), fx.Options(opts...))
}

func TestCheckTakesTheDefaults(t *testing.T) {
	home := home(t)

	require.NoError(t, app.Check(serverConfig(t)))

	assert.NoDirExists(t, home.ServerDir(), "checking touches nothing")
}

func TestCheckRefusesANetworkTheServerDoesNotServe(t *testing.T) {
	home(t)
	cfg := serverConfig(t)
	cfg.Network = config.Network{Mode: config.NetworkCloudflare, Address: "127.0.0.1:7444", PublicURL: "https://memory.example.com"}

	err := app.Check(cfg)

	require.ErrorIs(t, err, config.ErrInvalidNetwork)
}

func TestCheckRefusesAnEmbedderNoImplementationRuns(t *testing.T) {
	home(t)
	cfg := serverConfig(t)
	cfg.Embedding.Model = "word2vec"

	err := app.Check(cfg)

	require.ErrorIs(t, err, embedding.ErrUnknownModel)
}

func TestCheckRefusesAModelTypeNoImplementationRegistered(t *testing.T) {
	home(t)
	cfg := serverConfig(t)
	cfg.Providers["claude"] = config.Provider{Type: "gpt"}

	err := app.Check(cfg)

	require.ErrorContains(t, err, "gpt")
}

func TestOwnerIsTheAccountOnItsHost(t *testing.T) {
	owner := app.OwnerOf("ada", "studio.local")

	assert.Equal(t, "ada", owner.Name)
	assert.Equal(t, "studio", owner.Machine, "the .local of the local network says nothing of the machine")
	assert.Equal(t, "build-01", app.OwnerOf("ada", "build-01").Machine)
}

func TestRunTellsTheAdministrationHowTheServerStands(t *testing.T) {
	home := home(t)
	fetches := download.NewFetches()
	fetches.Report(download.Progress{Path: "bge-m3/model.onnx", Done: 5, Total: 10})
	started(t, serverConfig(t), fx.Decorate(func() *download.Fetches { return fetches }))

	status, err := client.NewAdmin(home).GetStatus(t.Context(), &rememberv1.GetStatusRequest{})

	require.NoError(t, err)
	assert.Equal(t, "bge-m3", status.GetEmbedder().GetModel())
	assert.True(t, status.GetEmbedder().GetReady())
	assert.Empty(t, status.GetEmbedder().GetError())
	assert.Nil(t, status.GetEmbedder().GetRetryAt())
	require.Len(t, status.GetEmbedder().GetDownloads(), 1)
	assert.Equal(t, int64(5), status.GetEmbedder().GetDownloads()[0].GetDoneBytes())
	assert.Equal(t, int64(10), status.GetEmbedder().GetDownloads()[0].GetTotalBytes())
}

func TestRunRunsTheWorkInTheBackgroundAndServesTheAdministration(t *testing.T) {
	home := home(t)
	var runner jobs.Runner
	started(t, serverConfig(t), fx.Populate(&runner))

	aside, err := runner.SetAside(t.Context())
	require.NoError(t, err)
	assert.Empty(t, aside, "the runner reads its ledger in the database of the server")
	listed, err := client.NewAdmin(home).ListPeople(t.Context(), &rememberv1.ListPeopleRequest{})
	require.NoError(t, err)
	require.Len(t, listed.GetPeople(), 1, "the owner is made at the first start")
	assert.Len(t, listed.GetPeople()[0].GetMachines(), 1, "with the machine of the server")
}

// rewriter is a model that rewrites every message into one search, and picks nothing.
type rewriter struct{}

func (rewriter) Type() string { return "scripted" }

func (rewriter) New(model.Spec) (model.Model, error) { return rewriter{}, nil }

func (rewriter) Complete(_ context.Context, req model.Request) (model.Response, error) {
	if strings.Contains(string(req.Schema), "queries") {
		return model.Response{Text: `{"queries":["the database of the server"]}`}, nil
	}
	return model.Response{Text: `{"picks":[]}`}, nil
}

func TestRunRecallsTheMemoryForAMessage(t *testing.T) {
	home := home(t)
	require.NoError(t, os.WriteFile(home.ConfigFile(), []byte(""+
		"providers:\n"+
		"  scripted: { type: scripted }\n"+
		"models:\n"+
		"  fast: { provider: scripted, model: any }\n"+
		"  strong: { provider: scripted, model: any }\n"), 0o600))
	started(t, serverConfig(t), fx.Provide(model.AsFactory(func() rewriter { return rewriter{} })))
	c, err := client.New(home, nil)
	require.NoError(t, err)

	_, err = c.StartRecall(t.Context(), &rememberv1.StartRecallRequest{
		Agent: "claude-code", SessionId: "s1", TurnIndex: 1, Message: "Which database does the server keep?",
	})
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		recall, err := c.GetRecall(t.Context(), &rememberv1.GetRecallRequest{SessionId: "s1", TurnIndex: 1})
		return err == nil && recall.GetState() == rememberv1.RecallState_RECALL_STATE_EMPTY
	}, 30*time.Second, 10*time.Millisecond, "the search of an empty memory finds nothing to recall")
}

func TestRunListsTheProjectsTheMemoryKnows(t *testing.T) {
	home := home(t)
	started(t, serverConfig(t))
	c, err := client.New(home, nil)
	require.NoError(t, err)

	projects, err := c.ListProjects(t.Context(), &rememberv1.ListProjectsRequest{})

	require.NoError(t, err)
	assert.Empty(t, projects.GetProjects(), "an empty memory knows no project")
}
