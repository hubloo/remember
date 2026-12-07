# Testing

- Every change comes with its tests. Go keeps 90 % of statements covered (`make test`, which runs
  `scripts/coverage.sh`); `main.go`, the generated code and the contract suites are left out.
- testify, the race detector, `t.Context()`, temporary directories (`t.TempDir()`, or
  `os.MkdirTemp("/tmp", …)` when a Unix socket needs a short path).
- `go test ./...` passes on the machine of any contributor with nothing to set up. No test depends on a
  variable of the environment a developer would set (a test sets its own, with `t.Setenv`; the one
  exception is the downloads folder below, without which its tests skip), on the network, or on
  the load of the machine: a test waits for a signal of the work it waits for, never a sleep, under
  a bound a busy machine never reaches. Two tests never share a name outside their temporary
  directory.
- The git of a test runs without the `GIT_*` variables of whoever runs the tests and without their
  configuration (`projecttest.Exec`, `projecttest.Environ`): `git rebase --exec` or a hook sets
  `GIT_DIR`, which would make it work on the repository of Remember itself, and the configuration
  of a person may rewrite the URLs it reads.
- Each interface has a contract suite that every implementation runs: a package
  `internal/<domain>/<domain>test` next to the interface whose `Run` takes a constructor; a domain
  with several interfaces has a `Run<Interface>` for each.
- The files of the contract suites are left out of the coverage, since the tests of the
  implementations run them, and listed one by one in `scripts/coverage.sh`. A new suite is added to
  that list and to this one; any other test helper counts. The suites: `agenttest`,
  `autostarttest`, `capturetest`, `credentialtest`, `downloadtest`, `embeddingtest`, `jobstest`,
  `journaltest`, `keystoretest`, `knowledgetest`, `mcptest`, `modeltest`, `persontest`,
  `projecttest`, `searchtest`, `secrettest`, `sessiontest`, `storetest`, `transporttest`.
- A fake that the tests of other domains share sits in a file of its own in the package of the
  contract it passes (`secrettest.Fake`), whose own test runs the contract on it: it counts in the
  coverage.
- A test that needs the program itself (a client starting the service, the end-to-end test of
  `internal/app`) builds `remember` once for its package, into a short temporary folder, with the
  race detector when the tests run with it, and stops every service it started before it ends.
- No test reaches a real model, a real login or the network. The language model is tested
  against a local mock of the Messages API through the base URL of its provider, or a fake of the
  interface. The embedder is tested against a fake; the binding of ONNX Runtime runs a tiny model kept
  in its testdata, on the runtime the cache of the downloads holds, and skips, saying so, when the
  cache has none: a test never downloads it. The tokenizer matches, the same way, the ids
  transformers gives to the texts of its testdata with the pinned `tokenizer.json`.
- The cache of the downloads is the folder `REMEMBER_TEST_DOWNLOADS` names, laid out as
  `server/downloads/`; Colony passes the variable to the tests. `colony run embedding:e2e` fills
  it as the server would, then runs the real model, measuring its speed and memory, and the other
  tests of its package on it, without cgo as `go install` builds the server. Go does not see the
  variable in its cache of results: after setting it, run the tests with `-count=1`.
- A domain is tested against the mocks of its interfaces (`make generate`) or a fake of its own; an
  implementation is tested against the real thing it drives (git, SQLite) in a temporary directory.
- `scripts/release.sh` is tested by `scripts/release_test.sh` (`colony run test:release`): each test
  replays a history on a throwaway repository, with a bare origin and a fake `gh`, and drives the
  questions of the script with `expect`. It runs with `/bin/bash`, the bash 3.2 of macOS.
- CI runs the tests on macOS in the groups of packages of `scripts/coverage.sh`, side by side, the
  slowest packages apart, each job within two minutes, then checks the threshold over the profiles
  of every group together. A test that changes nothing its package shares (no `t.Setenv`, no
  `t.Chdir`, no variable of the package it swaps) may run with `t.Parallel()`, as those of the
  slowest packages do.
- A test never bounds the time the machine takes to do work, which a busy runner exceeds: it proves
  what makes the work fast (what a filter reads, how many calls are made), and a benchmark measures
  it. A bound on time is the budget the code under test holds, against the next budget it would
  otherwise reach.
- Before pushing: `make lint` and `make test`.
