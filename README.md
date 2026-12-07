# Remember

One memory for all your coding agents, on every machine.

- **It remembers for you.** Every session becomes a journal, and what is worth knowing becomes
  knowledge your agents get at the right moment.
- **Everywhere you work.** One server you host, every machine paired to it: a session on any machine
  knows what the others learned.
- **Light where you code.** Nothing runs in the background on your machines; the server does the
  heavy work.
- **Nothing to manage.** You talk to your agent; the memory keeps itself.

## Why

A coding agent forgets everything between two sessions. The notes it can keep live on the machine,
in the folder it worked in: another checkout, a worktree or another machine starts from nothing.
Tools that watch every session and write a journal run a model and an index on the machine where you
code, and the memory they bring back rarely fits the message at hand.

Remember moves all of it to one server you host:

- **A journal of every session.** At the end of each turn, the agent's work goes to the server, which
  writes one short entry: what changed, why, what failed, what was decided. At the end of a session
  it writes a summary, the threads left undone, and the knowledge worth keeping.
- **Knowledge in three levels.** What holds for you wherever you work, for an organization, or for
  one project. A project is its git repository, the same on every machine, in every checkout.
- **The right memory at the right moment.** A session starts with a short recap of what its project
  knows. Then, for each of your messages, the server looks for what the memory holds about it, keeps
  only what changes what the agent should do, and hands it to the agent at its first action, without
  making you wait.
- **Three tools for the agent.** `search` and `get` read the memory; `remember` writes a fact, or
  forgets one, when you say so.

## Requirements

- Go 1.27.1 or later, to install it.
- On the server: macOS on Apple silicon, Claude Code installed and logged in, and about 3 GB of disk
  and of memory for the embedding model it downloads on its first start.
- On every machine: Claude Code, the first agent Remember plugs into.

## Install

On every machine, the server included:

```sh
go install github.com/hubloo/remember@latest
```

`@latest` is the last release; `@v0.4.0` installs a given version, and `@v0.4.0-rc.1` a release
candidate, which `@latest` skips once a final release exists. The notes of each version are in the
[releases](https://github.com/hubloo/remember/releases).

Go puts the command in the binaries folder of your Go workspace: add that folder to your `PATH` if
your shell does not find `remember`.

On the server:

```sh
remember install --network mtls --public-url https://memory.example.com:7444
remember pair
```

`install` starts the server with your session, then shows the first download of its embedding model
until it is ready: Ctrl-C stops watching, not the download. Run it from a shell where `claude` runs:
the server takes its `PATH`. On a Mac where your account is not logged in at the screen, as one
reached over ssh, the server runs at once, but after a restart it runs again only once your account
logs in: log in at the screen, which automatic login does at each boot when FileVault is off, and
run `install` again, for the server to start with the graphical session. `pair` prints a one-time
code for another machine of yours; `remember pair <name>` prints one for another person, whom the
server creates the first time. `remember users` lists the people and their machines, with when each
was last seen.

On each machine:

```sh
remember join <code>
remember setup claude-code
```

`join` pairs the machine with the server; `setup` plugs the hooks and the tools of Remember into
Claude Code and turns off its own memory. `remember setup claude-code --remove` puts everything back.

An app that starts the sessions of your agent itself plugs Remember into each of them instead of
`setup`, for each person it runs sessions for, without touching your settings:
`remember plug claude-code --json` prints the hooks, the tools and the environment a session needs,
and `remember status --json` how Remember stands for that person on the machine, or, with
`--local`, what the machine alone holds, without waiting for the server.

The first time, ask your agent to read the memory of its own tool and write what is still true with
`remember`.

When something does not work, `remember doctor` says what is wrong, on the server or on a machine,
and how to fix it.

## Use

You talk to your agent: it reads and writes the memory on its own. `remember status` tells whether
the machine reaches its server. `remember search`, `remember get`, `remember remember` and
`remember forget` do in your shell what the tools do for your agent: read the memory as it reads
it, teach it something, correct it, or delete what should not be kept.

The server calls a model for your work: with its own account, or with yours once you give it your
key. `remember credentials set claude-code` reads your key on its input and gives it to the server,
which keeps it sealed and never gives it back; `remember credentials remove claude-code` forgets
it, and `remember credentials` tells whose credentials your work runs with, and whether they fail.

## Documentation

- [The configuration](docs/conventions/config.md): the file of the server, its models and its
  network, and what an app that starts the sessions of your agent reads to plug Remember into them.

## Contributing

Start with [the guide for contributors](AGENTS.md): it explains how the repository is organized,
the everyday commands, and the conventions to read before you change a topic.

## License

Remember is licensed under the [Apache License, Version 2.0](LICENSE).
