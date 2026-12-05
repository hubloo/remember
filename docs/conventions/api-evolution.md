# API evolution

The schema in `proto/remember/v1` is read by clients and servers of different ages: every machine
updates `remember` when its owner runs `go install`, the server when its own does, so the hooks of
one version talk to the server of another. Every change keeps both readable.

## The API

- The schema is in `proto/remember/v1`, one file per service, linted by buf (`STANDARD`); the Go
  code generated from it is in `pkg/gen`.
  Each route is an RPC of a service whose `google.api.http` option names its method and path.
- An answer is JSON by default, with the names of the schema (`api_versions`) and every field,
  set or not; binary protobuf for a request whose `Accept` asks for `application/x-protobuf`.
- An answer that is not a success carries an `Error`: a stable code in `SCREAMING_SNAKE_CASE`
  (`NOT_FOUND`, `METHOD_NOT_ALLOWED`) and a sentence.
- The routes of the machines are served on the transport of the network (config.md), those of the
  administration on the Unix socket alone; a route of the administration asked over the network is
  not found (`NOT_FOUND`).

## Versions

- The routes are versioned in their path (`/v1/…`) and their messages in their package
  (`remember.v1`).
- `/v1/version` gives the version of Remember and the versions of the API it serves
  (`api_versions`). The client (`internal/client`) reads it with its first request of a process
  and refuses a server whose list lacks its own version (`INCOMPATIBLE_API`), saying which version
  each side speaks, rather than misread it; a hook then does what it does without a server.

## Additive changes only

- A new field is always optional, and its zero value means what an older peer already did: an
  empty string, a zero or an unspecified enum value is the sensible default, never a new behavior.
- A new enum value is ignored by an older peer, which falls back to the unspecified value.
- The client reads every message with `DiscardUnknown`, so that the fields a newer server adds never
  fail it.
- A field whose absence differs from its zero value is `optional` (presence is tracked).
- A JSON field a request has that the server does not know is ignored, so that a newer client still
  reaches an older server; but a route that would then answer that something changed while nothing
  did refuses it (`INVALID_ARGUMENT`). Binary protobuf ignores
  unknown fields everywhere.

## Never delete

- A field, an enum value or a message is never removed nor renamed: it is deprecated, then its
  number and its name are reserved (`reserved 6; reserved "workspace";`) so they are never reused.
- A field never changes its type or its number.

## Breaking changes

A change that cannot be additive is a new version of the API: new routes under `/v2/…` and new
messages in `remember.v2`, and `v2` added to `api_versions`. `/v1` keeps being served during a
transition, and `v1` kept in the list, until no supported client uses it.

## Checked in CI

`buf breaking` runs in CI on pull requests: it compares the schema with the one of the branch the
pull request merges into, with the `WIRE_JSON` rules of `buf.yaml`, so the binary encoding and the
JSON one both stay readable.
