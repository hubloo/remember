package hook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// The check of the version of the server, as the folder of the client keeps it: each hook is a
// process of its own, whose client would read the version before its first call, a round trip a
// recall of 300 ms cannot spare. A check stands for versionFresh: a server updated meanwhile to an
// API this remember does not speak fails the calls of the hooks that long at most, each with an
// error of its own.
const (
	versionFile  = "version.json"
	versionFresh = time.Hour
	maxVersion   = 4 << 10
)

// checkedVersion is when the hooks last found that a server serves an API.
type checkedVersion struct {
	Server    string    `json:"server"`
	API       string    `json:"api"`
	CheckedAt time.Time `json:"checked_at"`
}

// versions is the check of the version of the server of a hook: whether one stands, and whether a
// call of the hook got an answer, which the client gets once it found the version served.
type versions struct {
	path, server string
	now          time.Time
	fresh        bool
	served       atomic.Bool
}

// readVersions reads the check of the version of the server of home at now.
func readVersions(home config.Home, now time.Time) *versions {
	v := &versions{path: filepath.Join(home.ClientDir(), versionFile), server: serverOf(home), now: now}
	data, err := readLimited(v.path, maxVersion)
	var kept checkedVersion
	if v.server == "" || err != nil || json.Unmarshal(data, &kept) != nil {
		return v
	}
	age := now.Sub(kept.CheckedAt)
	v.fresh = kept.Server == v.server && kept.API == client.APIVersion && age >= 0 && age < versionFresh
	return v
}

// serverOf names the server the client of home calls: the one its pairing names, or the one of
// the machine; empty when the pairing does not read.
func serverOf(home config.Home) string {
	p, err := client.ReadPairing(home.ClientDir())
	switch {
	case errors.Is(err, client.ErrNotPaired):
		return "socket"
	case err != nil:
		return ""
	}
	return p.Server
}

// options are those of the client: the version checked, when a check stands.
func (v *versions) options() []client.Option {
	if v.fresh {
		return []client.Option{client.WithVersionChecked()}
	}
	return nil
}

// watch returns c, noting the calls of the hooks that got an answer.
func (v *versions) watch(c client.Client) client.Client {
	return &watched{Client: c, served: &v.served}
}

// keep keeps the check a call of the hook made, unless one stood already.
func (v *versions) keep() error {
	if v.fresh || !v.served.Load() {
		return nil
	}
	data, err := json.Marshal(checkedVersion{Server: v.server, API: client.APIVersion, CheckedAt: v.now})
	if err != nil {
		return fmt.Errorf("write the check of the version: %w", err)
	}
	return writePrivate(v.path, data)
}

// watched is a client that notes whether a call of the hooks got an answer, a success or an error
// of the server's: the client asks a route once it found the version served. An error the server
// answers the question of the version itself, which an older server with no such route would, is
// one its other routes would answer as well.
type watched struct {
	client.Client
	served *atomic.Bool
}

func (w *watched) note(err error) {
	if _, answered := errors.AsType[*client.Error](err); err == nil || answered {
		w.served.Store(true)
	}
}

func (w *watched) GetRecap(ctx context.Context, req *rememberv1.GetRecapRequest) (*rememberv1.GetRecapResponse, error) {
	resp, err := w.Client.GetRecap(ctx, req)
	w.note(err)
	return resp, err //nolint:wrapcheck // the error of the client, as it is
}

func (w *watched) StartRecall(ctx context.Context, req *rememberv1.StartRecallRequest) (*rememberv1.StartRecallResponse, error) {
	resp, err := w.Client.StartRecall(ctx, req)
	w.note(err)
	return resp, err //nolint:wrapcheck // the error of the client, as it is
}

func (w *watched) GetRecall(ctx context.Context, req *rememberv1.GetRecallRequest) (*rememberv1.GetRecallResponse, error) {
	resp, err := w.Client.GetRecall(ctx, req)
	w.note(err)
	return resp, err //nolint:wrapcheck // the error of the client, as it is
}

func (w *watched) SubmitTurns(ctx context.Context, req *rememberv1.SubmitTurnsRequest) (*rememberv1.SubmitTurnsResponse, error) {
	resp, err := w.Client.SubmitTurns(ctx, req)
	w.note(err)
	return resp, err //nolint:wrapcheck // the error of the client, as it is
}

func (w *watched) EndSession(ctx context.Context, req *rememberv1.EndSessionRequest) (*rememberv1.EndSessionResponse, error) {
	resp, err := w.Client.EndSession(ctx, req)
	w.note(err)
	return resp, err //nolint:wrapcheck // the error of the client, as it is
}
