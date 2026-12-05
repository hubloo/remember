// Package admin serves AdminService (proto/remember/v1/admin.proto): the people of the server, the
// pairing codes of their machines, the restore of a memory and how the server stands, served on the
// Unix socket alone, for the account of the server.
package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"go.uber.org/fx"
	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/convert"
	"github.com/hubloo/remember/internal/download"
	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/person"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// MaxRestore is the most a request of POST /v1/admin/restore holds, in bytes (docs/api.md).
const MaxRestore = 8 << 20

// errNotLocal is returned for a request of the administration that does not come from the server's
// own account: the API serves the administration on the socket alone, and its routes, asked by
// anyone else, are not found all the same.
var errNotLocal = errors.New("NOT_LOCAL")

// admin serves AdminService.
type admin struct {
	pairing   person.Pairing
	directory person.Directory
	records   records.Records
	embedder  embedding.Embedder
	fetches   *download.Fetches
}

// params are what the routes of AdminService take from Fx.
type params struct {
	fx.In

	Pairing   person.Pairing
	Directory person.Directory
	Records   records.Records
	Embedder  embedding.Embedder
	// Fetches are the fetches of the downloads running; none when the server downloads nothing.
	Fetches *download.Fetches `optional:"true"`
}

// routes returns the routes of AdminService.
func routes(in params) []api.Route {
	a := &admin{pairing: in.Pairing, directory: in.Directory, records: in.Records, embedder: in.Embedder, fetches: in.Fetches}
	return []api.Route{
		api.Handle(http.MethodPost, "/v1/admin/pairings", local(a.createPairing)),
		api.Handle(http.MethodGet, "/v1/admin/people", local(a.listPeople)),
		api.Handle(http.MethodDelete, "/v1/admin/machines/{machine_id}", local(a.removeMachine)),
		api.Handle(http.MethodGet, "/v1/admin/status", local(a.getStatus)),
		api.Handle(http.MethodPost, "/v1/admin/restore", local(a.restore), api.MaxBody(MaxRestore)),
	}
}

// local returns h, which serves the server's own account alone, whatever the listener let through.
func local[Req, Resp proto.Message](h api.Handler[Req, Resp]) api.Handler[Req, Resp] {
	return func(ctx context.Context, id transport.Identity, req Req) (Resp, error) {
		if id.Kind != transport.KindLocal {
			var none Resp
			return none, errNotLocal
		}
		return h(ctx, id, req)
	}
}

// createPairing makes a pairing code and returns it, the one time the server does, to the
// administration that asked for it over the socket.
func (a *admin) createPairing(ctx context.Context, _ transport.Identity, req *rememberv1.CreatePairingRequest) (*rememberv1.CreatePairingResponse, error) {
	issued, err := a.pairing.CreateCode(ctx, req.GetPerson())
	if err != nil {
		return nil, err
	}
	return &rememberv1.CreatePairingResponse{Code: issued.Text, ExpiresAt: convert.Timestamp(issued.ExpiresAt)}, nil
}

// listPeople answers the people of the server by name, each with their machines.
func (a *admin) listPeople(ctx context.Context, _ transport.Identity, _ *rememberv1.ListPeopleRequest) (*rememberv1.ListPeopleResponse, error) {
	listed, err := a.directory.List(ctx)
	if err != nil {
		return nil, err
	}
	answer := &rememberv1.ListPeopleResponse{}
	for _, paired := range listed {
		p := &rememberv1.AdminPerson{Person: convert.Person(paired.Person)}
		for _, m := range paired.Machines {
			p.Machines = append(p.Machines, convert.Machine(m))
		}
		answer.People = append(answer.People, p)
	}
	return answer, nil
}

// removeMachine removes a machine, whose requests are refused from then on.
func (a *admin) removeMachine(ctx context.Context, _ transport.Identity, req *rememberv1.RemoveMachineRequest) (*rememberv1.RemoveMachineResponse, error) {
	id, ok := convert.ID(req.GetMachineId())
	if !ok {
		return nil, fmt.Errorf("%w: the id is over those the server gives", person.ErrMachineNotFound)
	}
	if err := a.directory.RemoveMachine(ctx, id); err != nil {
		return nil, err
	}
	return &rememberv1.RemoveMachineResponse{}, nil
}

// restore writes the records of the request into the memory of the person it names, together or
// not at all.
func (a *admin) restore(ctx context.Context, _ transport.Identity, req *rememberv1.RestoreRequest) (*rememberv1.RestoreResponse, error) {
	if n := len(req.GetRecords()); n > records.RestoreLimit {
		return nil, fmt.Errorf("%w: a restore writes %d records at most, not %d", api.ErrPayloadTooLarge, records.RestoreLimit, n)
	}
	rs := make([]records.Restored, len(req.GetRecords()))
	for i, r := range req.GetRecords() {
		var err error
		if rs[i], err = restoredOf(r, i); err != nil {
			return nil, err
		}
	}
	target, err := a.directory.Find(ctx, req.GetPerson())
	if err != nil {
		return nil, err
	}
	ids, err := a.records.Restore(ctx, target.ID, rs)
	if err != nil {
		return nil, err
	}
	return &rememberv1.RestoreResponse{Ids: convert.WireIDs(ids)}, nil
}

// restoredOf returns the record r, at the place i of its restore, as the records restore it. A value
// of an enum the server does not know stays empty, which the records refuse for a kind that needs
// it.
func restoredOf(r *rememberv1.RestoredRecord, i int) (records.Restored, error) {
	created, err := convert.Time(r.GetCreatedAt(), fmt.Sprintf("records[%d].created_at", i))
	if err != nil {
		return records.Restored{}, err
	}
	kind, _ := convert.Kinds.Domain(r.GetKind())
	level, _ := convert.Levels.Domain(r.GetLevel())
	genre, _ := convert.Genres.Domain(r.GetGenre())
	nature, _ := convert.Natures.Domain(r.GetNature())
	origin, _ := convert.Origins.Domain(r.GetOrigin())
	state, _ := convert.States.Domain(r.GetState())
	return records.Restored{
		Ref:           r.GetRef(),
		Kind:          kind,
		Project:       convert.Project(r.GetProject()),
		Level:         level,
		CreatedAt:     created,
		Text:          r.GetText(),
		Session:       records.SessionKey{Agent: r.GetAgent(), ID: r.GetSessionId()},
		Genre:         genre,
		Nature:        nature,
		Origin:        origin,
		State:         state,
		Why:           r.GetWhy(),
		ReplacedByRef: r.GetReplacedByRef(),
	}, nil
}
