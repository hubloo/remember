# The API

The server serves one API over HTTP: the machines reach it over the network, the account of the
server over its Unix socket. Its contracts are in `proto/remember/v1`, one file per service, and
their comments are its documentation; how it changes without breaking an older peer is in
[api-evolution.md](conventions/api-evolution.md).

## Requests and answers

- A request is JSON, or binary protobuf under `Content-Type: application/x-protobuf`. An answer is
  JSON, with the names of the schema (`api_versions`) and every field, set or not; binary protobuf
  for a request whose `Accept` asks for `application/x-protobuf`.
- JSON follows the JSON mapping of protobuf: an id (`uint64`) is a string (`"88123"`), a time is
  RFC 3339 (`"2026-12-05T09:30:00Z"`), an enum value is its full name (`"KIND_FACT"`).
- A route with a body takes the whole request in it (`body: "*"`); a `GET` or a `DELETE` takes its
  fields in its path and its query, a name of the query a field of the request (`project.key`), a
  repeated field given once per value, an enum value its name or its number, bytes in base64. A
  field in the path wins over the same field in the body or the query; a name of the query the
  server does not know is ignored, as an unknown field of JSON.

  ```
  GET /v1/recap?project.key=github.com/golang/go&project.organization=github.com/golang&project.name=go
  ```

- An answer that is not a success carries an `Error`: a stable code and a sentence. When an id of
  the request names a record of the person of another kind than its route takes there, the `Error`
  names that kind too (`kind`): a `replaces` of `POST /v1/remember` that names a thread is
  `NOT_FOUND` with `KIND_THREAD`, which an older client reads as the `NOT_FOUND` it knows. An id
  that names nothing of the person names no kind (`KIND_UNSPECIFIED`), whoever else it names.
- Every answer of the API, a success, an error or a refusal, names the versions of the API the
  server serves in its header `Remember-Api-Versions`, separated by commas, so that a client checks
  it speaks one of them on the answer of its first request, without a request of its own
  ([api-evolution.md](conventions/api-evolution.md)). An answer `net/http` writes on its own, to a
  request it cannot read (400, 431), names none.

  ```
  Remember-Api-Versions: v1
  ```

| Status | Codes                                                                                    |
| ------ | ---------------------------------------------------------------------------------------- |
| 400    | `INVALID_ARGUMENT`: the request is not valid as it is; its sentence says why             |
| 400    | `BASE_URL_REFUSED`: credentials whose base URL leads to the networks of the server       |
| 400    | `BASE_URL_UNRESOLVED`: credentials whose base URL names a host that does not resolve     |
| 401    | `UNAUTHENTICATED`: a machine the server does not know; `PAIRING_REFUSED`: a join refused |
| 404    | `NOT_FOUND`: a route, a record, a recall, a person or a machine                          |
| 405    | `METHOD_NOT_ALLOWED`                                                                     |
| 409    | `NETWORK_OFF`, `PUBLIC_URL_MISSING`: a pairing code the server cannot make               |
| 413    | `PAYLOAD_TOO_LARGE`: a request over the limits of its route (below)                      |
| 429    | `RATE_LIMITED`: too many joins; the machine tries again later                            |
| 500    | `INTERNAL`: a problem of the server, logged without what the request held                |
| 503    | `UNAVAILABLE`: the server cannot tell whom a request is for yet; try again later         |

- A sentence never quotes the request: a body that does not read is refused with the name of the
  message it should hold, a field that does not read with its name alone.
- The server logs each request it answers with its method, the pattern of its route, its status
  and how long it took; never its path, its query nor its body. A request whose caller left before
  its answer is logged with the status 499, and answered nothing. An answer of status 500 or above
  is logged with its error as well, which never holds what the request held.

## The transports and the people

- **The network** serves the machines, in the mode of the configuration (`mtls` today,
  [config.md](conventions/config.md)). Each request acts for the person its machine is paired for,
  and reads nothing of another person.
- **The Unix socket** serves the account of the server: its administration, and the routes of the
  machines for the clients of that account. At its first start, the server makes its owner, a
  person named after the account it runs under, and a machine of the owner for itself, without a
  key (`Machine.key_id` empty): every request of the socket acts for that person and that machine.
- The server keeps when each machine was last seen (`Machine.last_seen_at`), which
  `remember users` lists: when it made its last request, to the minute. It records the first
  request of a machine, then none of its requests until a minute has passed, so that a burst of
  requests, such as the hooks of a turn, costs one write; it writes it in the background, so that
  no request waits for it nor fails with it, and drops it when too many wait for a database that
  does not answer. Each request of the socket is one of the machine of the server. A machine that
  made no request since it joined has no time: `remember users` says `never`.
- A route of the administration asked over the network is not found (`NOT_FOUND`), and
  `POST /v1/join` is served on the network alone.
- `remember pair` makes a code for another machine of the owner; `remember pair <name>` makes one
  for the person of that name, whom it creates when the server knows nobody by it.

## The routes

| Route                                       | RPC                                    | Served on       | What it does                                                                                                                                   |
| ------------------------------------------- | -------------------------------------- | --------------- | ---------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /v1/version`                           | `VersionService.GetVersion`            | network, socket | the version of the server and the versions of the API it serves                                                                                |
| `POST /v1/turns`                            | `TurnService.SubmitTurns`              | network, socket | takes the turns a machine queued; answers those it keeps and those it refuses for good                                                         |
| `POST /v1/sessions/{session_id}/end`        | `TurnService.EndSession`               | network, socket | ends a session: the server writes its summary, its threads and its facts                                                                       |
| `POST /v1/recalls`                          | `RecallService.StartRecall`            | network, socket | starts the recall of a message, and answers at once                                                                                            |
| `GET /v1/recalls/{session_id}/{turn_index}` | `RecallService.GetRecall`              | network, socket | where the recall of a turn stands, and its items once ready                                                                                    |
| `GET /v1/recap`                             | `RecapService.GetRecap`                | network, socket | the recap of a project, in Markdown                                                                                                            |
| `POST /v1/search`                           | `MemoryService.Search`                 | network, socket | the records that match a query, one line each                                                                                                  |
| `POST /v1/get`                              | `MemoryService.Get`                    | network, socket | records in full, by their ids                                                                                                                  |
| `POST /v1/remember`                         | `MemoryService.Remember`               | network, socket | keeps a fact, compared with what the memory knows                                                                                              |
| `POST /v1/forget`                           | `MemoryService.Forget`                 | network, socket | forgets a record for real                                                                                                                      |
| `GET /v1/projects`                          | `ProjectService.ListProjects`          | network, socket | the projects the memory of the person knows, by key                                                                                            |
| `PUT /v1/credentials/{type}`                | `CredentialsService.SetCredentials`    | network, socket | keeps the credentials of the person for a type of agent, from the machine of the caller; answers whether they changed                          |
| `DELETE /v1/credentials/{type}`             | `CredentialsService.RemoveCredentials` | network, socket | forgets them, the work of the person back on the server's own; answers whether there were some                                                 |
| `GET /v1/credentials`                       | `CredentialsService.ListCredentials`   | network, socket | per type of agent, whether the person gave their own, since when, the host of their base URL, and when and why they last failed; never the key |
| `POST /v1/join`                             | `PairingService.Join`                  | network         | pairs a machine with a pairing code                                                                                                            |
| `POST /v1/admin/pairings`                   | `AdminService.CreatePairing`           | socket          | makes a pairing code for the owner or another person                                                                                           |
| `GET /v1/admin/people`                      | `AdminService.ListPeople`              | socket          | the people and their machines                                                                                                                  |
| `DELETE /v1/admin/machines/{machine_id}`    | `AdminService.RemoveMachine`           | socket          | removes a machine, whose key never pairs again                                                                                                 |
| `POST /v1/admin/restore`                    | `AdminService.Restore`                 | socket          | writes records into the memory of a person with their original dates                                                                           |

## The limits

| What                         | Limit                                                                   |
| ---------------------------- | ----------------------------------------------------------------------- |
| A pairing code               | expires 10 minutes after it is made, burnt by its fifth wrong secret    |
| `POST /v1/join`              | 64 KiB, and 10 a minute per client address (`RATE_LIMITED`)             |
| `POST /v1/turns`             | 4 MiB and 100 turns per request, 1 MiB per turn                         |
| `POST /v1/recalls`           | 256 KiB; `session_so_far` holds the last 5 messages of the user at most |
| `POST /v1/search`            | answers the best 10 records                                             |
| `POST /v1/get`               | 50 ids                                                                  |
| `POST /v1/admin/restore`     | 500 records or 8 MiB per request                                        |
| `PUT /v1/credentials/{type}` | 16 KiB; a key of 4096 bytes, a base URL of 2048 at most                 |
| Any other request            | 64 KiB                                                                  |

A body over the bytes of its route is refused before it is read when its length says so, and as
soon as it passes them otherwise. A request over a limit of its route is refused whole
(`PAYLOAD_TOO_LARGE`), but for the turns and their count on `POST /v1/turns`, so that the queue of
a machine never stays blocked: a turn over 1 MiB in protobuf is refused alone, in `refused`, and the
turns past the first 100 of a request are in neither list, sent again with the next batch.

## Who calls what

- **The hooks of the agent** (`remember hook <moment>`): the start of a session reads the recap;
  the message of the user starts its recall, and the hook the agent does not wait for asks for it
  until it is no longer pending; the actions of the agent ask for it too when the server is near
  enough for their budget; the end of a turn sends the queue of the session to
  `POST /v1/turns`; the end of a session, once the server accepted all its turns, ends it. Once the
  server answered their sending, the end of a turn and the end of a session read the recap of the
  project, which the machine keeps for the next start. A turn the user interrupted, which ends
  without its hook, is queued by the next message, or by the end of the session. A hook also sends
  the queues other sessions of the machine left, then their end.
- **The MCP server of a session** (`remember mcp`): its tools `search` and `get` call the routes
  of the same names; `remember` calls `POST /v1/remember`, or `POST /v1/forget` to forget. A
  search in a project the memory does not know lists the projects from `GET /v1/projects`.
- **The commands**: `remember join` calls `POST /v1/join`; `remember status` calls
  `GET /v1/version`, then `GET /v1/credentials` from a server that serves the API of this remember,
  both of which `remember status --json` leaves out in a home without a pairing, and
  `remember status --local` always;
  `remember credentials set`, `remove` and `remember credentials` call the routes of the
  credentials;
  `remember search`, `get`, `remember` and `forget` call the routes the tools of the MCP server
  call, in the project of the working folder; `remember pair`, `remember users` and the restore
  call the routes of the administration, on the server's machine.

## Turns and sessions

- A turn is named by its session, as its agent names it, and its place in the session, from 1,
  counting every turn since the session began, across its resumes: the machine counts them from the
  transcript of the agent.
- `accepted` holds the turns the server committed before it answered; `refused`, the turns no
  version of the server would take as they are, each with its code. A turn the server could take
  later, such as one of an agent it does not know, is never refused. The machine removes both from
  its queue, and sends the others again. A failure of the server stops a batch at the turn it failed
  to keep: that turn and those after it are in neither list, so that no turn of a session is kept
  after one of its turns that was not.
- A turn sent twice and a recall started twice change nothing, so that a machine sends again
  whatever it is unsure the server got. A session ended again changes nothing when no turn arrived
  since its last end; a session resumed since gets its end written again for its new turns.

## What the server keeps

- The machine removes the secrets it recognizes from a turn trace and from the messages of a recall
  before they leave it.
- The server keeps a turn trace until it wrote its journal entry, and the messages of a recall until
  the recall is done; it never logs either.
- Forgetting is for real: `POST /v1/forget` takes no reason, since a reason kept would keep what it
  forgets, and answers the id deleted and the ids of the records rewritten without it.
- A restore run again brings back what was forgotten since: the server keeps no trace of it.
- The credentials a person gives for the calls of a model the server makes for their work are sealed
  under the key of the server, bound to the person and the type of the agent, and stay with the
  machine that gave them: removing that machine forgets them, and credentials it gives while it is
  removed are refused, `UNAUTHENTICATED`. No answer holds a key, nor a whole base URL, only its
  host, and no log either. A base URL whose host is an address of the server's own networks, or a
  name that resolves to one, is refused, `BASE_URL_REFUSED`; one whose host does not resolve within
  3 s, `BASE_URL_UNRESOLVED`; a base URL in plain http, one whose host is not in ASCII, a key that
  is no key or empty, and a type the server takes no credentials of, `INVALID_ARGUMENT`: each
  sentence says why, without the key nor the base URL (config.md).

## Pairing

1. `remember pair [<name>]` asks `POST /v1/admin/pairings` for a code, which it prints: the one
   time the server returns it.
2. The code is `remember1:` followed by the base64url, without padding, of a `PairingCode`: the
   address of the server (its public URL), its network mode, in `mtls` the key id of the key of its
   certificate, the identifier of the code, 16 random bytes in base64url, and a secret of 32 random
   bytes. It serves once, expires 10 minutes after it is made, and is burnt by its fifth wrong
   secret; the server keeps the SHA-256 of the secret alone, and never logs the code.
3. `remember join <code>` makes the key of the machine (P-256) and a self-signed certificate of it.
   In `mtls`, it presents that certificate and checks that the certificate of the server holds the
   key the code pins before it sends anything; in `cloudflare`, where Cloudflare presents its own
   certificate, it checks the certificate of the address as any HTTPS client does. It sends
   `POST /v1/join`: the identifier and the secret of the code, the name of the machine and its
   public key.
4. The server refuses a request that is not valid as it is (`INVALID_ARGUMENT`), such as one whose
   public key is not a P-256 one, before it looks at the code. It compares the SHA-256 of the
   secret with the hash it keeps, in constant time, and the public key with the key the transport
   proved the machine holds, in `mtls` the key of the client certificate: a join whose transport
   proved no key, whatever the mode, is refused. A code unknown, used, expired or burnt, a wrong
   secret and a key the transport did not prove are refused alike (`PAIRING_REFUSED`), so that
   nobody learns which. A key registered already, or removed, is refused too (`PAIRING_REFUSED`),
   with a message that says so: only the holder of the right secret, whose transport proved the
   key, learns it. A join that succeeds consumes the code, registers the key for the person, and
   answers the person and the machine.
5. A machine removed is refused at its next request, and its key never pairs again, since it may be
   in the wrong hands: the machine joins again with a new key.

A public key travels as the DER of its SubjectPublicKeyInfo. Its key id is the SHA-256 of that DER,
in base64url without padding.
