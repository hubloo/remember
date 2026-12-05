package transport_test

import (
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/internal/transport/mocks"
)

// listener provides l in the group of the listeners.
func listener(l transport.Listener) fx.Option {
	return fx.Supply(fx.Annotate(l, fx.ResultTags(`group:"listeners"`)))
}

func TestModuleServesEveryListener(t *testing.T) {
	answer := func(text string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, text) })
	}
	first, firstAddress := loopback(t, identifyAs(local))
	second, secondAddress := loopback(t, identifyAs(local))
	app := fxtest.New(t,
		fx.Supply(zerolog.Nop()),
		listener(transport.Listener{Name: "socket", Transport: first, Handler: answer("first")}),
		listener(transport.Listener{Name: "network", Transport: second, Handler: answer("second")}),
		transport.Module,
	)

	app.RequireStart()
	defer app.RequireStop()

	_, body := get(t, firstAddress())
	assert.Equal(t, "first", body, "each listener its own handler")
	_, body = get(t, secondAddress())
	assert.Equal(t, "second", body)
}

// brokenListener fails every Accept, as a listener whose socket broke.
type brokenListener struct{}

func (l brokenListener) Accept() (net.Conn, error) { return nil, errors.New("broken") }
func (l brokenListener) Close() error              { return nil }
func (l brokenListener) Addr() net.Addr            { return &net.TCPAddr{} }

func TestModuleShutsTheProcessDownWhenAnyServerFails(t *testing.T) {
	healthy, _ := loopback(t, identifyAs(local))
	broken := mocks.NewTransport(t)
	broken.EXPECT().Listen(mock.Anything).Return(brokenListener{}, nil)
	broken.EXPECT().Address().Return("tcp:broken")
	app := fxtest.New(t,
		fx.Supply(zerolog.Nop()),
		listener(transport.Listener{Name: "socket", Transport: healthy, Handler: tellsTheKind}),
		listener(transport.Listener{Name: "network", Transport: broken, Handler: tellsTheKind}),
		transport.Module,
	)

	app.RequireStart()
	defer app.RequireStop()

	select {
	case signal := <-app.Wait():
		assert.Equal(t, transport.ServeExitCode, signal.ExitCode)
	case <-time.After(10 * time.Second):
		t.Fatal("the process was never shut down")
	}
}
