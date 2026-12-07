// Package client is the client of the server the commands of a machine use: the hooks of the
// agent, the MCP server of a session, `remember join`, the administration. It reaches the server
// this machine is paired with over mutual TLS, as the pairing in the folder of the client says, or
// the server of this very machine over its Unix socket when the machine is paired with none. It
// speaks the API of docs/api.md, in JSON unless told to speak protobuf, and checks that the server
// serves its version of the API on the answers of its calls, without a request of its own.
package client

import (
	"context"
	"errors"

	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// APIVersion is the version of the API the client speaks, which the server must serve.
const APIVersion = "v1"

var (
	// ErrUnreachable is returned when nothing reached the server: no connection, a dial or a
	// handshake that failed or ran out of time, a request that never left. The server did nothing,
	// so that a hook falls back on what the machine keeps, and a write is safe to send again.
	ErrUnreachable = errors.New("UNREACHABLE")
	// ErrIncompatibleAPI is returned when the server answers a failure and does not serve
	// APIVersion: the client refuses it rather than misread it. A success is kept whatever the
	// server serves, since the server did what it was asked.
	ErrIncompatibleAPI = errors.New("INCOMPATIBLE_API")
	// ErrUnexpectedAnswer is returned for an answer the client cannot read, such as one too large, or
	// not in the encoding it asked for.
	ErrUnexpectedAnswer = errors.New("UNEXPECTED_ANSWER")
	// ErrInvalidTurn is returned by SubmitTurns for a turn the client cannot send, such as one with a
	// text that is not UTF-8: nothing is sent, and the queue cleans the turn or drops it rather than
	// send it again as it is, which would block the turns after it.
	ErrInvalidTurn = errors.New("INVALID_TURN")
)

// The codes of the errors the server answers (docs/api.md), each wrapped in an *Error.
var (
	// ErrInvalidArgument is answered for a request that is not valid as it is.
	ErrInvalidArgument = errors.New("INVALID_ARGUMENT")
	// ErrUnauthenticated is answered to a machine the server does not know, or no longer knows: the
	// server refused its key.
	ErrUnauthenticated = errors.New("UNAUTHENTICATED")
	// ErrPairingRefused is answered to a join the server refuses.
	ErrPairingRefused = errors.New("PAIRING_REFUSED")
	// ErrNotFound is answered for a route, a record, a recall, a person or a machine the server does
	// not know.
	ErrNotFound = errors.New("NOT_FOUND")
	// ErrMethodNotAllowed is answered for a route asked with another method than its own.
	ErrMethodNotAllowed = errors.New("METHOD_NOT_ALLOWED")
	// ErrNetworkOff is answered for a pairing code asked while the network of the server is off.
	ErrNetworkOff = errors.New("NETWORK_OFF")
	// ErrPublicURLMissing is answered for a pairing code asked while the server has no public URL.
	ErrPublicURLMissing = errors.New("PUBLIC_URL_MISSING")
	// ErrBaseURLRefused is answered for credentials whose base URL leads to the networks of the
	// server: an address of them, or a name that resolves to one.
	ErrBaseURLRefused = errors.New("BASE_URL_REFUSED")
	// ErrBaseURLUnresolved is answered for credentials whose base URL names a host the server
	// cannot resolve, which may resolve later.
	ErrBaseURLUnresolved = errors.New("BASE_URL_UNRESOLVED")
	// ErrPayloadTooLarge is answered for a request over the limits of its route.
	ErrPayloadTooLarge = errors.New("PAYLOAD_TOO_LARGE")
	// ErrRateLimited is answered for a join among too many: the machine tries again later.
	ErrRateLimited = errors.New("RATE_LIMITED")
	// ErrInternal is answered for a problem of the server.
	ErrInternal = errors.New("INTERNAL")
	// ErrUnavailable is answered when the server could not tell who a request comes from.
	ErrUnavailable = errors.New("UNAVAILABLE")
)

// Client is the server as the commands of a machine reach it: one method per route the machines
// call (docs/api.md), each taking and returning the messages of the API.
//
// Each call ends when ctx ends: the caller gives the deadline of each call, a short one for a hook.
// The connection a call opens is the client's, kept for the calls after it: its dial, the TLS
// handshake included, does not end with the call but within a bound of its own, so that a server
// that accepts and never answers holds nothing of the machine for long.
//
// A call fails with ErrUnreachable only when nothing reached the server; with an *Error, which
// wraps the sentinel of its code, when the server answered one; with ErrIncompatibleAPI when the
// server answered a failure and does not serve APIVersion. The Client tells whether it does from
// the versions of the API an answer names, or, for a failure whose answer names none, from the
// version of the server, read with a request of its own; once the server serves APIVersion, it
// checks no more.
// Any other failure, an answer that never came among them, may have happened after the server did
// its work. An error says what failed, never what was asked nor answered, and a Client logs
// nothing.
//
// A Client is safe for concurrent use.
type Client interface {
	// GetVersion returns the version of the server and the versions of the API it serves, without
	// checking them.
	GetVersion(ctx context.Context, req *rememberv1.GetVersionRequest) (*rememberv1.GetVersionResponse, error)
	// SubmitTurns sends turns of the queues of the machine, and answers which the machine removes:
	// ErrInvalidTurn, sending nothing, when one of them cannot be sent.
	SubmitTurns(ctx context.Context, req *rememberv1.SubmitTurnsRequest) (*rememberv1.SubmitTurnsResponse, error)
	// EndSession tells the server that a session ended.
	EndSession(ctx context.Context, req *rememberv1.EndSessionRequest) (*rememberv1.EndSessionResponse, error)
	// StartRecall starts the recall of the message of a turn.
	StartRecall(ctx context.Context, req *rememberv1.StartRecallRequest) (*rememberv1.StartRecallResponse, error)
	// GetRecall returns where the recall of a turn stands: ErrNotFound for one the server does not
	// hold, which the machine takes for no recall.
	GetRecall(ctx context.Context, req *rememberv1.GetRecallRequest) (*rememberv1.GetRecallResponse, error)
	// GetRecap returns the recap of a project.
	GetRecap(ctx context.Context, req *rememberv1.GetRecapRequest) (*rememberv1.GetRecapResponse, error)
	// Search returns the records that match a query.
	Search(ctx context.Context, req *rememberv1.SearchRequest) (*rememberv1.SearchResponse, error)
	// Get returns records in full, by their ids.
	Get(ctx context.Context, req *rememberv1.GetRequest) (*rememberv1.GetResponse, error)
	// Remember keeps a fact, compared with what the memory knows.
	Remember(ctx context.Context, req *rememberv1.RememberRequest) (*rememberv1.RememberResponse, error)
	// Forget forgets a record for real.
	Forget(ctx context.Context, req *rememberv1.ForgetRequest) (*rememberv1.ForgetResponse, error)
	// ListProjects returns the projects the memory of the person knows, by key.
	ListProjects(ctx context.Context, req *rememberv1.ListProjectsRequest) (*rememberv1.ListProjectsResponse, error)
	// SetCredentials gives the server the credentials of the person for a type of agent, which the
	// work of the server for the person runs with, and answers whether they changed:
	// ErrInvalidArgument, sending nothing, for credentials without a type.
	SetCredentials(ctx context.Context, req *rememberv1.SetCredentialsRequest) (*rememberv1.SetCredentialsResponse, error)
	// RemoveCredentials forgets the credentials of the person for a type of agent, and answers
	// whether any were kept: ErrInvalidArgument, sending nothing, for a request without a type.
	RemoveCredentials(ctx context.Context, req *rememberv1.RemoveCredentialsRequest) (*rememberv1.RemoveCredentialsResponse, error)
	// ListCredentials tells, for each type of agent the server takes credentials of, whether the
	// person gave their own; never their key.
	ListCredentials(ctx context.Context, req *rememberv1.ListCredentialsRequest) (*rememberv1.ListCredentialsResponse, error)
}

// Admin is the server as its administration reaches it, over its Unix socket: one method per
// route of the administration (docs/api.md), with the guarantees of a Client.
type Admin interface {
	// GetVersion returns the version of the server and the versions of the API it serves, without
	// checking them.
	GetVersion(ctx context.Context, req *rememberv1.GetVersionRequest) (*rememberv1.GetVersionResponse, error)
	// CreatePairing makes a pairing code, which the answer holds once.
	CreatePairing(ctx context.Context, req *rememberv1.CreatePairingRequest) (*rememberv1.CreatePairingResponse, error)
	// ListPeople returns the people of the server and their machines.
	ListPeople(ctx context.Context, req *rememberv1.ListPeopleRequest) (*rememberv1.ListPeopleResponse, error)
	// RemoveMachine forgets the key of a machine.
	RemoveMachine(ctx context.Context, req *rememberv1.RemoveMachineRequest) (*rememberv1.RemoveMachineResponse, error)
	// GetStatus tells how the server stands: whether its embedder is ready, and how far the files
	// it fetches stand.
	GetStatus(ctx context.Context, req *rememberv1.GetStatusRequest) (*rememberv1.GetStatusResponse, error)
	// Restore writes records into the memory of a person with their original dates.
	Restore(ctx context.Context, req *rememberv1.RestoreRequest) (*rememberv1.RestoreResponse, error)
}
