package transport

import (
	"context"
	"errors"
	"fmt"
	stdlog "log"
	"net/http"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"go.uber.org/fx"
)

// ErrUnavailable is the reason Listener.Refuse is given when the transport could not tell who a
// request comes from, such as when the machines cannot be read.
var ErrUnavailable = errors.New("UNAVAILABLE")

// Listener is a way into the server: the transport it accepts connections on and the handlers of
// its requests. The trust of one listener never reaches another: each has its own handlers.
type Listener struct {
	// Name names the listener in the logs: socket, network.
	Name      string
	Transport Transport
	// Handler serves the requests of the server's own account and of paired machines, the identity
	// in their context.
	Handler http.Handler
	// Join serves the requests of a joining machine alone, its key in their context
	// (JoiningKeyFrom); nil refuses them as unknown. Only the listener of the network serves one.
	Join http.Handler
	// Refuse answers a request no handler may serve: reason is ErrUnauthenticated when the
	// transport knows no one it may serve, ErrUnavailable when it could not tell; never more, so that
	// nothing of the keys or the machines of the server reaches the answer. Nil answers 401
	// Unauthorized and 503 Service Unavailable, each without a body.
	Refuse func(w http.ResponseWriter, r *http.Request, reason error)
	// Sightings is told the machine of each request Handler serves, before Handler hands it on: the
	// server's own machine for the server's own account, the paired machine for one of the network;
	// never a machine joining, which is none yet. Nil is told nothing.
	Sightings Sightings
}

// ServeExitCode is the exit code of the process when a server stops on its own.
const ServeExitCode = 1

// The bounds of a connection. readTimeout runs from the first byte of a request to the end of its
// body, so that a body that stalls closes its connection; writeTimeout from the end of its headers
// to the end of its answer, leaving its handler a minute at least, and ends the context of the
// request then; idleTimeout closes a connection that waits that long between two requests, so that
// a machine removed since keeps none open.
var (
	readTimeout  = time.Minute
	writeTimeout = 2 * time.Minute
	idleTimeout  = 2 * time.Minute
)

// shutdownTimeout bounds how long the stop of a listener waits for the requests running to end,
// within the stop of the server, so that the modules that stop after it have their own time: the
// requests still running then are cut.
var shutdownTimeout = 10 * time.Second

// Handler returns the handler of l: each request reaches the handler of l, or its join for a
// joining machine, with the identity its transport proved in its context, or is refused, its
// connection closed, before any route reads it; the sightings of l are told the machine of each
// request the handler of l serves. The context of a request ends once the time of its answer is
// up, for its transport and its route to stop the work no one will read.
func Handler(l Listener, log zerolog.Logger) http.Handler {
	log = log.With().Str("listener", l.Name).Logger()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), writeTimeout)
		defer cancel()
		r = r.WithContext(ctx)
		id, err := l.Transport.Identify(r)
		if err == nil {
			err = l.admits(id)
		}
		if err != nil {
			refuse(l, log, w, r, err)
			return
		}
		next := l.Handler
		switch {
		case id.Kind == KindJoining:
			next = l.Join
		case l.Sightings != nil:
			l.Sightings.Seen(id.Machine)
		}
		next.ServeHTTP(w, r.WithContext(WithIdentity(r.Context(), id)))
	})
}

// admits tells whether a handler of l serves id, or why none does.
func (l Listener) admits(id Identity) error {
	switch {
	case !id.valid():
		return fmt.Errorf("an identity that says too little: %w", ErrUnauthenticated)
	case id.Kind == KindJoining && l.Join == nil:
		return fmt.Errorf("a machine joining a listener that serves no join: %w", ErrUnauthenticated)
	}
	return nil
}

// refuse answers a request no handler may serve. The reason goes to the logs alone: the caller
// learns nothing of the keys or the machines of the server.
func refuse(l Listener, log zerolog.Logger, w http.ResponseWriter, r *http.Request, err error) {
	reason, status := ErrUnauthenticated, http.StatusUnauthorized
	// Anyone who reaches the listener may knock: only a failure to tell is news.
	event := log.Debug()
	if !errors.Is(err, ErrUnauthenticated) {
		reason, status = ErrUnavailable, http.StatusServiceUnavailable
		event = log.Warn()
	}
	event.Err(err).Msg("refuse a request")
	w.Header().Set("Connection", "close")
	if l.Refuse != nil {
		l.Refuse(w, r, reason)
		return
	}
	w.WriteHeader(status)
}

// Serve starts an HTTP server on the transport of l when the process starts and stops it when the
// process stops, serving Handler(l): it waits for the requests running until the context of the
// stop ends, then closes their connections. A server that fails while running shuts the process
// down with ServeExitCode: a server its machines cannot reach must not keep running as if it were
// healthy.
func Serve(lc fx.Lifecycle, shutdowner fx.Shutdowner, l Listener, log zerolog.Logger) {
	handler := Handler(l, log)
	log = log.With().Str("listener", l.Name).Logger()
	srv := &http.Server{
		Handler: handler, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: readTimeout, WriteTimeout: writeTimeout, IdleTimeout: idleTimeout,
		ErrorLog: stdlog.New(serverLog{log: log}, "", 0),
		// OPTIONS * is identified as any request is, rather than answered by net/http on its own.
		DisableGeneralOptionsHandler: true,
	}
	lc.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			ln, err := l.Transport.Listen(ctx)
			if err != nil {
				return fmt.Errorf("listen on %s: %w", l.Transport.Address(), err)
			}
			log.Info().Str("address", l.Transport.Address()).Msg("listening")
			go func() {
				if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
					log.Error().Err(err).Msg("serve")
					if err := shutdowner.Shutdown(fx.ExitCode(ServeExitCode)); err != nil {
						log.Error().Err(err).Msg("shut down after the server failed")
					}
				}
			}()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			ctx, cancel := context.WithTimeout(ctx, shutdownTimeout)
			defer cancel()
			err := srv.Shutdown(ctx)
			if err == nil {
				return nil
			}
			// The requests still running when the stop runs out of time are cut, rather than left to
			// outlive the server.
			log.Warn().Err(err).Msg("close the connections the stop left")
			if err := srv.Close(); err != nil {
				return fmt.Errorf("close the server: %w", err)
			}
			return nil
		},
	})
}

// serverLog writes what an HTTP server reports to the logs of the server: a handshake that failed
// at debug, since anyone on the network can cause one, anything else, such as a panic of a
// handler, as an error.
type serverLog struct {
	log zerolog.Logger
}

func (l serverLog) Write(p []byte) (int, error) {
	text := strings.TrimSpace(string(p))
	event := l.log.Error()
	if strings.HasPrefix(text, "http: TLS handshake error") {
		event = l.log.Debug()
	}
	event.Str("report", text).Msg("the server reports")
	return len(p), nil
}
