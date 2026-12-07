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
| Branches, commits, pull requests, releases         | [docs/conventions/git.md](docs/conventions/git.md)                     |
| Configuration: the file, the environment, defaults | [docs/conventions/config.md](docs/conventions/config.md)               |
| Generated code                                     | [docs/conventions/generated.md](docs/conventions/generated.md)         |
| API: evolving proto/, versions                     | [docs/conventions/api-evolution.md](docs/conventions/api-evolution.md) |
| API: the routes, their transports, pairing         | [docs/api.md](docs/api.md)                                             |
| The memory: records, index, jobs, prompts          | [docs/memory.md](docs/memory.md)                                       |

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
  the agent, a journal entry, a fact. Never log, store in clear or return a key, a token or a
  pairing code, but for a pairing code returned once, over the Unix socket, to the administration
  that made it (docs/conventions/config.md).
- Edit generated code by hand.
- Write a private name anywhere: code, docs, tests, examples, commits, pull requests. Nothing of a
  person, a company or a client. An example that needs a repository uses an existing public
  open-source repository; otherwise, a made-up name.

## Colony

This repository runs through Colony: each agent works in an environment of its own (a worktree of
one clone every environment shares, its installs ready), and the installs, builds and tests of
every agent go through one queue sized to this Mac. In an environment (`colony env show` says which
one you are in):

- Run the commands of colony.yaml through Colony: `colony test`, `colony lint`,
  `colony typecheck`, `colony build`, `colony format`, `colony install`, and `colony check` before
  you push; `colony run <name>` runs one declared under `extra:`. Arguments for the command go
  after `--`.
- A heavy command that colony.yaml does not declare yet goes under `extra:` in colony.yaml, then
  `colony run <name>`.
- Start the processes of colony.yaml, a dev server among them, with `colony start`; lease, open
  and drive a simulator or an emulator with `colony device` (lease, open, ui, tap, shot).
- Fetch with `colony sync`, then rebase onto the default branch of origin: the clone is shared.
- Commit work in progress rather than stash it: the stash is shared too. Your environment is your
  worktree: never `git worktree`.

In an environment, the guard of Colony refuses `make`, `go build|test|run|generate|vet`,
`golangci-lint`, `pnpm`, `npm`, `yarn`, `npx`, `bun`, `xcodebuild`, `swift build|test|run`, `cargo`,
`gradle`, `./gradlew`, `docker` (but `ps`, `logs`, `inspect`, `images`), `simctl`, `adb`,
`emulator`, `maestro`, the dev servers (`pnpm dev`, `npx vite`, `expo start`), `git fetch`, `git
pull`, `git stash` and `git worktree`, and says what to run instead. Everything else runs as usual:
`gh`, `git commit` and `git push`, scripts, reading and writing files.
