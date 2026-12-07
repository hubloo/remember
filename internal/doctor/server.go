package doctor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// serverTimeout bounds the call that asks the server its version: a server that does not answer
// within it does not answer a hook either.
const serverTimeout = 5 * time.Second

// serverCheck tells whether this machine reaches its server, and whether the server speaks the API
// of this remember.
type serverCheck struct {
	home config.Home
	// connect returns the client of the server, as the commands of the machine make it.
	connect func() (client.Client, error)
}

// NewServerCheck returns the check of the server the commands of home reach: the one of its
// pairing, over mutual TLS with the key of keys, or the one of this machine, over its socket.
func NewServerCheck(home config.Home, keys keystore.KeyStore) Check {
	return serverCheck{home: home, connect: func() (client.Client, error) { return client.New(home, keys) }}
}

func (serverCheck) Name() string { return "server" }

func (c serverCheck) Run(ctx context.Context) Result {
	p, err := client.ReadPairing(c.home.ClientDir())
	paired := err == nil
	if err != nil && !errors.Is(err, client.ErrNotPaired) {
		return Fail("the server is not reached without a pairing this machine can read", "fix the pairing first")
	}
	where, fixUnreachable := "the server of this machine", "start it: `remember install`; or join yours: `remember join <code>`"
	if paired {
		where = "the server at " + p.Server
		fixUnreachable = "check that the server runs, with `remember doctor` on its machine, and that this machine reaches " + p.Server
	}
	server, err := c.connect()
	if errors.Is(err, config.ErrInvalidHome) {
		return Fail(err.Error(), "join your server, which this machine reaches over the network at any length of its home folder: "+
			"`remember join <code>`; or set REMEMBER_HOME to a shorter path for the server of this machine")
	}
	if err != nil {
		return Fail(fmt.Sprintf("the client of %s cannot be made: %v", where, err), fixJoin)
	}
	ctx, cancel := context.WithTimeout(ctx, serverTimeout)
	defer cancel()
	version, err := server.GetVersion(ctx, &rememberv1.GetVersionRequest{})
	switch {
	case errors.Is(err, transport.ErrUnpinnedServer):
		return Fail(where+" does not hold the key this machine pinned when it joined: it is not the server this machine joined",
			"if your server made a new key, "+fixJoin+"; otherwise its address leads elsewhere")
	case errors.Is(err, keystore.ErrNoKey):
		return Fail("the key of this machine is missing: the server knows the machine by it", fixJoin)
	case errors.Is(err, keystore.ErrKeyExposed):
		return Fail(fmt.Sprintf("the key of this machine is open to others: %v", err),
			fmt.Sprintf("keep it to yourself: `chmod 700 %s` and `chmod 600` on its files; or %s", c.home.ClientDir(), fixJoin))
	case errors.Is(err, keystore.ErrInvalidKey):
		return Fail(fmt.Sprintf("the key of this machine cannot be read: %v", err), fixJoin)
	case errors.Is(err, client.ErrForeignServer):
		return Fail(err.Error(), "stop the server of the other user, and keep the home folder of Remember, "+c.home.Dir+", to yourself")
	case errors.Is(err, client.ErrUnauthenticated):
		return Fail(where+" refuses the key of this machine: it no longer knows the machine", fixJoin)
	case errors.Is(err, context.DeadlineExceeded):
		return Fail(fmt.Sprintf("%s does not answer within %s", where, serverTimeout), fixUnreachable)
	case errors.Is(err, client.ErrUnreachable):
		return Fail(fmt.Sprintf("%s cannot be reached: %v", where, err), fixUnreachable)
	case err != nil:
		return Fail(fmt.Sprintf("%s answers an error: %v", where, err), "read the log of the server, server/remember.log in the home folder of its machine")
	}
	if !slices.Contains(version.GetApiVersions(), client.APIVersion) {
		return Fail(fmt.Sprintf("%s, remember %.40s, serves the api %.40s, and this remember speaks %s", where,
			version.GetVersion(), cmp.Or(strings.Join(version.GetApiVersions(), ", "), "none"), client.APIVersion),
			"update the older one: `go install github.com/hubloo/remember@latest`, then `remember install` again on the server")
	}
	return OK(fmt.Sprintf("%s answers: remember %.40s, the api %s", where, version.GetVersion(), client.APIVersion))
}
