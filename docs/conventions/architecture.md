# Architecture

## The pieces

Remember is one binary, `remember`, built from `main.go`. The same binary is the server and the
client of every machine.

- **The server** (`remember serve`): runs all the time on one machine the person hosts, and does
  all the heavy work. It keeps the memory of each person in its database; writes the journal of
  every turn and the end of every session with a language model; indexes everything for full-text
  and semantic search; runs the recall of each message; builds the recap of each project. It
  serves the machines over the network (`mtls` today, config.md) and its administration (people,
  pairing, restore) over a Unix socket only its account opens (`0600`). `remember install` starts
  it with the session of its account, through a LaunchAgent.
- **The client** (every other command): runs, does its job and exits. On a machine where one codes,
  nothing of Remember runs in the background: the hooks of the agent (`remember hook <moment>`)
  compute the project, queue the turn, send the queue, fetch the recap and the recall; the MCP
  server (`remember mcp`) lives for one session and serves the three tools of the agent. A client
  keeps only a cached recap per project and a queue per session, so that a session starts with
  memory and nothing is lost while the server is unreachable.
- **The administration** (`remember pair`, `remember users`, `remember restore`): over the Unix
  socket of the server, on the server's machine only.

The API is `net/http`, its routes versioned in their path (`/v1/…`), its contracts in protobuf in
`proto/` (api-evolution.md). Every request of a machine acts for the one person the machine is
paired for, and no request reads the memory of another person.

Who a request comes from is proved by its transport before any route reads it, and handed to the
route in its context (`internal/transport`): over the network, the machine whose key the request
proves and the person it is paired for; over the Unix socket, the owner, the person the server
makes for its account at its first start, and the server's own machine. A machine the server does
not know reaches the join alone, and only while a pairing code is pending; anyone else is refused
before any route.

## What happens to a turn

1. **Start of a session**: the hook computes the project (its git remote, else its folder name),
   asks the server for the recap within 3 s, time enough for a server on another continent to
   answer over a new connection, and prints it for the agent; when the server does not answer in
   time, the cached recap, with its age.
2. **The user's message**: a hook keeps the turn on the machine, and another sends the message for
   recall, which the agent does not wait for. The server rewrites it into search queries with the
   fast model, searches the memory (full text and embeddings, fused by rank), and lets the strong
   model pick 0 to 3 entries, each with what it changes for this message.
3. **The agent's first actions**: the hook of the message waits for the recall to be ready, and
   keeps it on the machine; the hook of an action gives it to the agent as added context, asking the
   server itself only when the server is near enough. A recall not delivered by the end of the turn
   waits for the next one.
4. **The end of the turn**: the hook builds the turn trace (the message, the actions, the answer),
   removes the secrets it recognizes from each text whole, then trims it; a text it has no time to
   clean within the budget of the hook is dropped, never sent as it was. It queues the trace and
   sends the queue. Once the server answered, the hook asks it for the recap of the project and
   caches the answer whole: the next session of the project starts with a recap at most one turn
   old, even when the server does not answer its start in time. The server writes one journal
   entry with the strong model, or none for a trivial turn, then deletes the raw trace.
5. **The end of the session** (its hook, which the agent does not wait for, or a long silence): the
   server writes the summary, the threads left undone, and the facts the session taught, each
   compared with what is known. Its hook caches the recap of the project too, as the end of a turn
   does.

## The rule of abstraction

Everything that touches the outside goes through an interface named in our own vocabulary, with
implementations behind it.

- The domain packages (`internal/<domain>`) define their interfaces and know no technology.
- The implementations live in sub-packages named after their technology (`…/sqlite`,
  `…/claudecode`, `…/onnx`); Fx picks the one to wire at start, from the configuration
  (config.md). An implementation chosen by a `type` in the configuration registers a factory
  under that type; a type no implementation registered is refused at start, with the known ones.
  The Autostart is picked by the system the program runs on, not by the configuration: on a system
  no implementation is for, it answers `UNSUPPORTED_SYSTEM`.
- Each interface has a contract test suite that every implementation passes (testing.md).
- No agent and no model provider is known to the core: each plugs in through its own
  implementation.

| Concept          | Role                                                  | Today                                 | Later                     |
| ---------------- | ----------------------------------------------------- | ------------------------------------- | ------------------------- |
| Storage          | a repository per domain (persistence.md)              | `sqlite`                              | `postgres`                |
| Full-text search | the words of the entries, the summaries and the facts | `sqlite` (FTS5)                       | —                         |
| Embedder         | a text into a vector                                  | `onnx` (bge-m3 on ONNX Runtime)       | other models              |
| Language model   | a prompt into an answer, for one role (fast, strong)  | `claudecode` (`claude` in print mode) | other providers           |
| Agent            | its hooks, its settings, its plug, its turns          | `claudecode`                          | `codex`, …                |
| Transport        | the server and its machines                           | `mtls`, `unixsocket` (administration) | `cloudflare`, plain HTTPS |
| Key store        | the key of a machine                                  | `file` (`0600`)                       | the keychain              |
| Provider keys    | the keys of the providers, sealed on the server       | `sealed` (AES-256-GCM, `server/key`)  | the keychain              |
| Resolver         | the addresses of the base URL of a person             | `dns` (the resolver of the system)    | —                         |
| Secret filter    | what never leaves a machine                           | `patterns`                            | —                         |
| Queue            | the records of a session until the server has them    | `files` (a file per session)          | —                         |
| Autostart        | start the server with the session of its account      | `launchagent`                         | `systemd`                 |
| Downloads        | the model and the runtime the server fetches once     | `https` (pinned version and checksum) | —                         |

The clock and the generation of identifiers are injected as well, so that tests are deterministic.

## The domains

How the domains of the memory work together, from a turn trace to a recall, is in
[memory.md](../memory.md): the records, the index, the work in the background and the prompts.

| Package               | What it owns                                                                |
| --------------------- | --------------------------------------------------------------------------- |
| `internal/app`        | assembles the server, serves it; its install, its keys, its administration  |
| `internal/config`     | the configuration of the server and of the client                           |
| `internal/database`   | opening the database, the migrations                                        |
| `internal/store`      | the unit of work over the repositories                                      |
| `internal/person`     | the people, their machines, pairing codes                                   |
| `internal/records`    | what the kinds of records share; any record by its id: `get`, the restore   |
| `internal/journal`    | the journal entries and their writer                                        |
| `internal/session`    | the sessions, their end: summary, threads left                              |
| `internal/knowledge`  | the facts, their level, merging and contradictions; forgetting any record   |
| `internal/search`     | the index: full text, vectors, the fusion by rank                           |
| `internal/embedding`  | the embedder and its implementations                                        |
| `internal/download`   | the files the server fetches once, each checked against its pin             |
| `internal/model`      | the language model, its roles, its implementations                          |
| `internal/secret`     | the keys of the providers, sealed under the key of the server               |
| `internal/credential` | the credentials each person gives for their work, and their failures        |
| `internal/recall`     | the recall of a message: rewrite, search, selection, delivery               |
| `internal/recap`      | the recap of a project within its budget                                    |
| `internal/jobs`       | the work in the background: bounded model calls, retries, what always fails |
| `internal/api`        | the routes of the server                                                    |
| `internal/transport`  | the listeners and their implementations                                     |
| `internal/keystore`   | the key of a machine, or of the server, and its certificate                 |
| `internal/client`     | the client of the server the commands use                                   |
| `internal/machine`    | the commands of a machine where one codes: join, setup, plug, status, mcp   |
| `internal/hook`       | the hooks of the agent: what each moment of a session does on the machine   |
| `internal/project`    | the identity of a project, computed on the machine                          |
| `internal/capture`    | the turn trace, the secret filter, the queue of a session                   |
| `internal/agent`      | the agents Remember plugs into: hooks, settings, transcripts                |
| `internal/mcp`        | the MCP server of a session and its three tools                             |
| `internal/doctor`     | what is wrong and how to fix it                                             |
| `internal/autostart`  | starting the server with the session of its account                         |

A new domain gets its line here in the change that creates it.
