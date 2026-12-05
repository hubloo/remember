# remember

Remember is one memory for all the coding agents of a person, on every machine. A server the person
hosts keeps a journal of every session, distils knowledge from it, gives each session a recap of
its project at start, and slips the right memory to the agent for each message. The machines where
one codes run nothing in the background: the hooks of the agent send its work to the server and
read the memory from it, and the agent reads and writes it through three tools.

Remember is one Go program, `remember`: `remember serve` is the server, and every other command is
a client of it, or the administration of it over its Unix socket. It is open source (Apache-2.0)
and installed with `go install github.com/hubloo/remember@latest`.

## Hard rule

**Before you touch a topic, read the doc that covers it.** Do not infer rules from the existing
code. If a doc and the code disagree, the doc wins: fix the code, or update the doc in the same
change.

| Topic                                              | Doc                                                                    |
| -------------------------------------------------- | ---------------------------------------------------------------------- |
| Architecture, the rule of abstraction              | [docs/conventions/architecture.md](docs/conventions/architecture.md)   |
| Go code: layout, Fx, interfaces, naming, errors    | [docs/conventions/go-style.md](docs/conventions/go-style.md)           |
| Storage: repositories, SQL, migrations             | [docs/conventions/persistence.md](docs/conventions/persistence.md)     |
| Tests, coverage                                    | [docs/conventions/testing.md](docs/conventions/testing.md)             |
| Comments                                           | [docs/conventions/comments.md](docs/conventions/comments.md)           |
| Branches, commits, pull requests                   | [docs/conventions/git.md](docs/conventions/git.md)                     |
| Configuration: the file, the environment, defaults | [docs/conventions/config.md](docs/conventions/config.md)               |
| Generated code                                     | [docs/conventions/generated.md](docs/conventions/generated.md)         |
| API: evolving proto/, versions                     | [docs/conventions/api-evolution.md](docs/conventions/api-evolution.md) |

## Layout

```
main.go             the program remember and its commands, the one Go file at the root
internal/<domain>/  the packages of the server and of the client, one Fx module each that gives Fx something
pkg/gen/            the Go code generated from proto/
pkg/kit/            the shared kit: cli, config, logger
pkg/version/        the build metadata
proto/              the contracts of the API (buf)
docs/conventions/   the conventions
scripts/            repository scripts
```

## Everyday commands

`make help` lists them. The ones you need most: `make install` (once, for the git hooks),
`make build`, `make lint`, `make test`, `make generate`, `make drift`.

## Language

Everything in the repository is written in English: code, comments, docs, error messages and logs.

## Never

- Mention Claude or any AI in commits, PR titles, PR descriptions or code comments. Claude Code is
  named only as the agent Remember plugs into and the program its server runs for its models.
- Commit anything under `docs/superpowers/` or `.superpowers/`.
- Read the environment outside `pkg/kit/config`.
- Log, or return to anyone but its owner, what a session holds: a message, a response, an action of
  the agent, a journal entry, a fact. Never log, store in clear or return a key, a token or a pairing
  code (docs/conventions/config.md).
- Edit generated code by hand.
- Write a private name anywhere: code, docs, tests, examples, commits, pull requests. Nothing of a
  person, a company or a client. An example that needs a repository uses an existing public
  open-source repository; otherwise, a made-up name.
