# Configuration

- Remember needs nothing set up: every setting has a default. A server with no configuration file
  runs its models through the Claude Code of its account and listens on its Unix socket alone.
- The environment and the configuration file are read only by `pkg/kit/config`: the environment
  into structs tagged `env:"…"`, the file into structs tagged `yaml:"…"`. A setting of the
  environment wins over the file.
- Every variable Remember reads starts with `REMEMBER_`: its hooks run in the shells of agents and
  projects, whose own variables must never change how it behaves. `PATH` is the one variable not
  starting with `REMEMBER_` that Remember writes for itself: `remember install` copies the `PATH` of
  its shell into the job of the server, since launchd starts a job with
  `/usr/bin:/bin:/usr/sbin:/sbin` alone and the server runs `claude` for its models. The `claude` of
  a model call and the one of `remember doctor` are the other places: Remember sets and removes the
  variables of Claude Code below for them. Setup writes one in the settings of Claude Code too: the
  variable that turns off its memory (the memory of setup, below).
- `CLAUDE_CONFIG_DIR` is the one exception Remember reads: the folder Claude Code keeps its
  settings in when the user moved it from `~/.claude`. Only the commands that read or change those
  settings read it, `remember setup`, its removal, `remember plug` and the doctor, and setup and the
  doctor give it to the `claude` they run; the hooks and the server never do. It is an absolute
  path, else refused (`INVALID_AGENT_FOLDER`).
- `remember install` writes into the job of the server its home folder, and the settings of the
  network its flags give (`--network`, `--address`, `--public-url`), or else its environment, or
  else the server it replaces: the server runs with the network `remember serve` would run with in
  the shell of the install, an install run again keeps the network of the one before, and the file
  decides what none gives.
- `remember install` loads the job of the server into the graphical session of its account. An
  account without one, as on a headless Mac reached over ssh, gets it in its background session
  instead, which launchd names `user/<uid>` where the graphical one is `gui/<uid>`: the server runs
  at once, but after a restart it runs again only once the account logs in. Logged in at the
  screen, which automatic login does at each boot when FileVault is off, `remember install` run
  again starts the server with the graphical session; `remember doctor` says which session holds
  the server.

| Variable              | Default                                                 |
| --------------------- | ------------------------------------------------------- |
| `REMEMBER_HOME`       | `~/.remember`: the data of the server and of the client |
| `REMEMBER_LOG_LEVEL`  | `info`                                                  |
| `REMEMBER_LOG_PRETTY` | `false`                                                 |
| `REMEMBER_NETWORK`    | the `network.mode` of the file, `off` without one       |
| `REMEMBER_ADDRESS`    | the `network.address` of the file, `:7444` without one  |
| `REMEMBER_PUBLIC_URL` | the `network.public_url` of the file, empty without one |
| `REMEMBER_INTERNAL`   | unset; `1` switches Remember off in a session           |
| `CLAUDE_CONFIG_DIR`   | `~/.claude`: settings of Claude Code, for setup, plug   |

`REMEMBER_INTERNAL=1` switches Remember off in a session: its hooks and `remember mcp` exit at once,
before they read the home folder, and the MCP server serves no tool. The server sets it in the
claude of a model (below); a host that cannot give a session a home of its own sets it in that
session (the plug of a host, below).

## The home folder

Everything Remember keeps lives under its home folder, readable by its owner alone (`0700`). Its
path is absolute, else refused (`INVALID_HOME`). The socket of the server, `server/remember.sock`,
must fit the 103 bytes of a Unix socket path, and only what uses it checks that it does, refusing a
home whose socket is longer before it makes anything (`INVALID_HOME`): the server, which listens on
it (`remember serve`, `remember install`), and `remember provider`, which keeps the keys of that
server; the administration, which dials it (`remember pair`, `remember users`, `remember restore`);
and a command of a home paired with no server, which reaches the server of this machine through it.
At such a home without a pairing, the hooks queue the turns as for a server out of reach, until the
person joins one, and `remember mcp` logs why to `client/hooks.log` and exits. A home paired with a
server over the network never opens the socket, and takes any length: `remember join`,
`remember status --json` before it and every command of the machine after it work there, as a host
keeps the home of each person deep in a folder of its own (the plug of a host, below).

| Path                   | What it holds                                                                          |
| ---------------------- | -------------------------------------------------------------------------------------- |
| `config.yaml`          | the configuration of the server, optional (below)                                      |
| `server/remember.db`   | the memory of every person of the server (persistence.md)                              |
| `server/remember.sock` | the socket of the administration and of the clients of the server's own account        |
| `server/key`           | the key that seals the secrets of the server (`0600`)                                  |
| `server/secrets/`      | the keys of the providers, sealed with it                                              |
| `server/tls/`          | the key of the server (`0600`) and its self-signed certificate, in `mtls`              |
| `server/downloads/`    | the runtime and the models the server fetched, each checked against its pin            |
| `server/remember.log`  | the log of the server                                                                  |
| `server/model/`        | the empty folder `work/` of the model calls, and the instructions of each (`0600`)     |
| `server/remember.lock` | held by the running server, so that two servers never share the home folder            |
| `client/`              | the key of the machine and its certificate (`0600`)                                    |
| `client/pairing.json`  | the server this machine is paired with, its pinned key, the machine (`0600`)           |
| `client/recaps/`       | the last recap of each project                                                         |
| `client/queue/`        | the queue of each session, until the server confirms it                                |
| `client/sessions/`     | the state of each session, its recall included (`0600`), forgotten 7 days untouched    |
| `client/forgotten`     | the tombstones of the records forgotten from this machine within the hour (`0600`)     |
| `client/hooks.log`     | the log of the hooks and of the MCP server of each session; `hooks.log.1` past 8 MiB   |
| `client/agents/`       | what setup changed in the settings of agents, kept for `--remove`, the doctor and plug |

## The variables of a model call

A provider of type `claude-code` runs `claude` with the environment of the server, and these
variables of Claude Code set or removed:

- `REMEMBER_INTERNAL=1`: the hooks of Remember exit at once, should one run despite the flags of
  the call.
- `ANTHROPIC_BASE_URL`: the `base_url` of the provider, when it has one.
- `CLAUDE_CODE_MAX_OUTPUT_TOKENS`: the bound of the request, when it sets one.
- `CLAUDE_CODE_MAX_RETRIES=2`: the ten retries of claude, over minutes, would turn a key refused
  into a timeout.
- `CLAUDE_CODE_EFFORT_LEVEL`: the effort of the request (`low`, `medium`, `high`), or the default
  of its role when it names none: `low` for `fast`, `medium` for `strong`. It is the `effortLevel`
  of `--settings` too: claude would otherwise think as hard as the account's settings, the settings
  of the model or this variable of the account say, whatever the call is worth. A `maxEffortLevel`
  of the account still applies, and only ever lowers it.
- `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` and `CLAUDE_CODE_ENABLE_TELEMETRY=0`: no update
  check, metric, report of errors or telemetry, the request of the model alone.
- `REMEMBER_MODEL_KEY`: the key of the provider, when it has one, which the `apiKeyHelper` of the
  call prints to claude.
- Removed, and emptied in `--settings`, when the provider has a key: `ANTHROPIC_API_KEY`,
  `ANTHROPIC_AUTH_TOKEN` and `CLAUDE_CODE_OAUTH_TOKEN`, so that the key is the one credential;
  `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_VERTEX` and `CLAUDE_CODE_USE_FOUNDRY`, so that the
  provider of the key is the one provider.
- Removed: `CLAUDECODE`, `CLAUDE_CODE_ENTRYPOINT` and `CLAUDE_CODE_SSE_PORT`, through which a server
  started from a Claude Code session would run each call as a part of it.

Each variable set but the key, and each one emptied, is in the `env` of the `--settings` of the
call too: Claude Code lays the `env` of the account's settings over its environment, and the `env`
of `--settings` over the account's, so that the account cannot change what a call sets. The key is
in `REMEMBER_MODEL_KEY` alone, never in an argument, which any account of the machine can read, nor
in a file: the `apiKeyHelper` of `--settings` prints it from there, and claude sends it as
`X-Api-Key` and as a bearer token. Without a key, claude runs under the login and the credentials
of the account, its settings included.

A call for the work of a person who gave the server their own credentials (the credentials of the
people, below) runs with those, whatever the provider holds:

- `REMEMBER_MODEL_KEY` is the key of the person, which the `apiKeyHelper` prints, and the
  credentials variables above are removed and emptied, as with a key of the provider.
- `ANTHROPIC_BASE_URL` is the base URL of the person; without one, it is removed and emptied, so
  that claude calls the API of Anthropic. The `base_url` of the provider goes with the key of the
  server, and never applies.
- `ANTHROPIC_CUSTOM_HEADERS` is removed and emptied: the headers of the server's environment or of
  its account, which may prove the server to a gateway of its own, never reach an address a person
  gives.

## The claude of the doctor

`remember doctor` runs `claude --version` and `claude auth status --json` as the server runs
`claude`, so that what the shell of the doctor holds never passes for what the server has: from `/`,
out of the settings of any project, with the environment of the doctor and these variables set or
removed:

- `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` and `CLAUDE_CODE_ENABLE_TELEMETRY=0`, as in a model
  call.
- Removed: `CLAUDECODE`, `CLAUDE_CODE_ENTRYPOINT` and `CLAUDE_CODE_SSE_PORT`, as in a model call.
- When the server starts with the session, for `claude auth status`: `PATH` is the one its job
  starts with, and `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN`,
  `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_VERTEX` and `CLAUDE_CODE_USE_FOUNDRY` are removed: the
  job never gets them from a shell. A server started by `remember serve` takes the environment of
  its shell, which the doctor keeps.

## The claude of setup

`remember setup` and its removal run `claude --version`, `claude mcp add-json --scope user remember`
and `claude mcp remove --scope user remember`, so that Claude Code writes its own `.claude.json`
under its lock. They find `claude` as the server does, on the `PATH` or where its installers put
it, and run it from the home folder, with the environment of the command and these variables set or
removed:

- `HOME`: the home folder; `CLAUDE_CONFIG_DIR`: the folder of the settings when the user moved it,
  removed otherwise.
- `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` and `CLAUDE_CODE_ENABLE_TELEMETRY=0`, as in a model
  call.
- Removed: `CLAUDECODE`, `CLAUDE_CODE_ENTRYPOINT` and `CLAUDE_CODE_SSE_PORT`, as in a model call.

Setup refuses a Claude Code older than 2.1.118, the first with `PostToolBatch` (`AGENT_TOO_OLD`),
and one it does not find (`AGENT_NOT_FOUND`).

## The hooks of setup

`remember setup` installs `remember hook <moment>` at `SessionStart`, `UserPromptSubmit`,
`PostToolBatch`, `Stop` and `StopFailure`, and `SessionEnd`. Claude Code waits for each hook up to
its timeout, 10 s, 30 at the end of a turn, but for the recall of a message and the end of a
session, which it runs without waiting for them (`"async": true`, and `--async` on their command
line): all they do is talk to the server, which a server far away takes seconds to answer over a
new connection. Told so by `--async`, each of their calls takes up to 5 s, rather than the 300 ms of
a recall and the second of an end that the agent waits for.

The start of a session waits 3 s at most for the recap, well under the 10 s Claude Code gives it:
over a new connection, a server on another continent answers after three round trips, those of TCP,
of TLS and of the request, about a second in all at a quarter of a second each, and more on a slow
network; half of it would leave such a machine on the recap it keeps about one start in three. Past
it, the hook prints the recap the machine keeps (memory.md, the recap). The end of a turn, once the
server answered the sending of its queue, asks for the recap of the project within the same 3 s, one
request more on the connection the sending opened, and keeps it; the end of a session does the same
within its own budget. A recap that fails leaves the one kept as it was, and never fails the hook.

A message has two hooks, which Claude Code runs side by side. The one it waits for, `--local`, keeps
the turn on the machine, and queues the turn before when the user interrupted it, without the
server: it ends before the end of the turn can run, so that the queue keeps the turns in their
order. It cleans that turn within a second, the user waiting for it: what it has no time to clean is
dropped. The one it does not wait for, `--async --watch`, starts the recall, then watches it: it
asks the server where the recall stands, 250 ms after each answer, until it is no longer pending,
and keeps the answer in the state of the session (`client/sessions/`), for the actions to deliver.
It watches for 50 s at most, under the 60 s setup gives it, and stops as soon as the state no longer
awaits the recall: an action delivered it or let it go, or the session ended. A question the server
leaves without an answer is asked again, and one it fails at (`INTERNAL`, `UNAVAILABLE`, any other
5xx) up to 3 times; any other error it answers, `NOT_FOUND` included, is no recall. The answer kept
holds 5 items at most, each text cut to 1 KiB, and as many as fit 16 KiB as the state writes them: a
state holds 3 recalls at most, those of the turn before, of this one and of the next, under the 64
KiB a state is read to.

An action asks the server itself for a recall, unless the server took longer to start it than the
300 ms an action gives a question: that server is too far for the actions, which deliver the answer
the hook of the message kept, with no call of their own. A near server's settled answer counts over
the answer kept, which stands in for a question the server leaves without one: a record forgotten
since is not delivered. The hook told `--async` without `--watch`, as an older setup installed it
with a timeout of 10 s, does not watch, and leaves the questions to the actions. The hook of a
message without any flag, as a still older setup installed it, does what both do but the watch, and
waits for the server no longer than a recall; a remember that does not know the flags ignores them,
and does it in each hook.

A `claude -p` that ends before the hook of its message is done cancels it, as Claude Code does every
async hook of a headless session that ends. The state stays whole, written only by replacing its
file: that turn goes without its recall when the server is far, the actions of a near one ask for
it, and its trace is queued at its end all the same. The hook of the end of a session goes on after
Claude Code exits. Setup run again brings the hooks an older one installed up to date, which
`remember doctor` asks for until then. The setup of an older remember does not know these hooks for
Remember's, and would add its own beside them: to go back to an older remember, run
`remember setup claude-code --remove` with this one first.

## The memory of setup

`remember setup` turns off the memory Claude Code keeps on its own, which Remember replaces, in the
settings of the user: `autoMemoryEnabled` is `false`, and their `env` sets
`CLAUDE_CODE_DISABLE_AUTO_MEMORY` to `1`, beside the variables the user keeps there. Claude Code
decides from that variable first, trimmed and in any case: `1`, `true`, `yes` and `on` turn its
memory off and `0`, `false`, `no` and `off` on, whatever `autoMemoryEnabled` says; any other value,
an empty one included, leaves it to `autoMemoryEnabled`. It lays the `env` of the user settings over
the environment a session starts with, where a program that starts its sessions may set the
variable to `0`: the memory stays off whatever that environment. The `env` of the settings of a
project, of managed settings or of `--settings` lays over the user's in turn.

Setup keeps what each value was, for `--remove` to put it back: the variable as it was, or its
absence, and the absence of the `env` that holds it; a value the user changed since setup is theirs,
and stays. A variable that already turns the memory off stays as it is, with nothing to put back;
one of another value is set to `1`, its value kept for `--remove`. `remember doctor` counts the
memory off when the variable turns it off, and asks for setup again where `autoMemoryEnabled` is
`false` and the variable leaves the memory to it, as an older setup left them. Without the record of
setup, `--remove` takes out the hooks and the MCP server of Remember but leaves the memory as it is,
since nothing says what it was: `autoMemoryEnabled` at `false` and a variable that turns the memory
off stay, and the command names them.

## The plug of a host

A program that starts the sessions of an agent itself, such as an app that drives agents, plugs
Remember into each session in place of `remember setup`, without writing the settings of the user,
for the person whose home folder `REMEMBER_HOME` names: each person has their own home, and joins
their own server into it (`REMEMBER_HOME=<home> remember join`). The home may be of any length: a
home paired over the network never opens the socket of the server (the home folder, above). A
session the program cannot give a home of its own gets `REMEMBER_INTERNAL=1` instead, which
switches Remember off in it. The program runs two commands with that home in their environment,
and reads the JSON they print on their standard output, whose names and codes never change.

`remember status --json` prints one object, and exits 0 whatever the server answers: only a problem
of the machine fails it, as it fails `remember status` (`INVALID_HOME`, `PAIRING_EXPOSED`,
`KEY_EXPOSED`, `INVALID_KEY`, queues it cannot read). It writes nothing: it reads the key of the
machine without ever making one. It waits 3 s for the server, or what `--timeout` gives, where
`remember status` waits 10 s unless given one, and counts the queues within the same deadline,
beside the question. A home without a pairing asks no server: its person has not joined one from
this machine. A field that does not apply is left out. The texts of the server and of the pairing
come without their control and format characters, the names and the versions cut past 64
characters, the address of the server past 256. Once the server gives a version of the API this
remember speaks, `remember status --json` asks it whose credentials the work of the person runs
with, within the same deadline, as `remember status` does.

```json
{
  "version": "v0.4.0",
  "paired": true,
  "server": "https://memory.example.com:7444",
  "person": "ada",
  "machine": "laptop",
  "answers": true,
  "server_version": "v0.4.0",
  "api": "v1",
  "queued": 0,
  "credentials": { "claude-code": "own" },
  "problem": ""
}
```

| Field                   | What it says                                                                                                                                                                                                             |
| ----------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `version`               | the version of this remember                                                                                                                                                                                             |
| `paired`                | whether the home holds a pairing this remember reads; `server`, `person`, `machine` are what it holds                                                                                                                    |
| `answers`               | whether the server gave its version within the deadline, asked only with a pairing                                                                                                                                       |
| `server_version`, `api` | that version, and the versions of the API it serves, as `Remember-Api-Versions` lists                                                                                                                                    |
| `queued`                | how many records the queues hold for the server, left out when not counted in time                                                                                                                                       |
| `credentials`           | per type of agent, `own` or `server`: whose credentials the calls of a model for the person run with; left out when the server does not tell, such as one that does not answer or is older than the credentials          |
| `credentials_failure`   | per type of agent whose credentials of the person fail, the code of their last failure (`REFUSED`, `UNREACHABLE`, `MODEL_NOT_FOUND`, `TIMEOUT`, `UNSEALABLE`, `UNRESOLVED`, `BASE_URL_REFUSED`); left out when none fail |
| `problem`               | what keeps Remember from working for the person, empty for nothing                                                                                                                                                       |

- `NOT_PAIRED`: the home holds no pairing, or one this remember cannot read (`paired` is false
  then), or the machine of its pairing lost its key, or its server no longer knows the machine,
  which it removed: the person joins, or joins again, into the home, which replaces the pairing.
- `UNREACHABLE`: the server gives no version within the deadline: nothing reached it, it failed, or
  what answers at its address does not hold the key the pairing pinned. The hooks queue the turns
  until it answers.
- `INCOMPATIBLE`: the server serves no version of the API this remember speaks, or the pairing
  reaches it in a mode this remember does not speak (`UNSUPPORTED_MODE`): update the older one.
- `CREDENTIALS_REFUSED`: the provider refused the credentials the person gave the server, at its
  last call with them; their work waits until they work again, or the person gives them again, or
  others (`remember credentials set`). Any problem above comes first.
- `CREDENTIALS_FAILING`: the credentials the person gave the server failed otherwise at its last
  call with them, the code of the failure in `credentials_failure`; their work waits alike. A
  refusal comes first, and any problem above.

`remember status --json --local` reads the home alone and asks no server, for a program that decides
from it whether to plug Remember into a session it is about to start: the hooks work with the
server out of reach, queuing the turns for it and starting the session with the recap the machine
keeps, while a far server, or one out of reach, would hold the program up to the deadline. It
prints the same object without the fields only the server tells (`answers`, `server_version`,
`api`, `credentials`, `credentials_failure`), and names only a problem the home tells: `NOT_PAIRED`,
for a home without a pairing this remember reads or a machine that lost its key, and
`INCOMPATIBLE`, for a pairing in a mode this remember does not speak; never `UNREACHABLE` nor a
problem of the credentials. It reads the pairing, the key of the machine and the queues, and dials
nothing. It counts the queues within 500 ms, leaving `queued` out past them, should another process
hold their lock longer than the few milliseconds of a file. It exits as `remember status --json`
does, 0 but for a problem of the machine, and refuses `--timeout` (exit 2): it has no server to
wait for. A remember older than `--local` refuses the flag as it refuses any flag it does not know
(`unknown flag: --local`, exit 1): the program may then ask `remember status --json`.
`remember status --local` prints the lines of `remember status` the home holds, the server, the
pairing and the queues, and a line `key` when the machine lost its key, which only a join makes
again. It reads the key as `--json --local` does, never making one, and exits 0 but for a problem of
the machine, a key others can read or that holds no key among them.

`remember plug <agent> --json` prints what the program gives one session of the agent, and writes no
file. An agent Remember does not know is refused with the known ones, as setup refuses it; Claude
Code, `claude-code`, is the one today. The plug runs in Claude Code 2.1.118 or later, the oldest
setup installs Remember in (the claude of setup, above): the program runs an older one without it.

```json
{
  "present": false,
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/Users/you/go/bin/remember hook session-start",
            "timeout": 10
          }
        ]
      }
    ],
    "…": []
  },
  "mcp_servers": {
    "remember": {
      "type": "stdio",
      "command": "/Users/you/go/bin/remember",
      "args": ["mcp"],
      "env": {}
    }
  },
  "env": { "CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1" },
  "min_claude_code": "2.1.118"
}
```

- `hooks` is the `hooks` object of the settings of Claude Code: the hooks setup installs, as it
  writes them into settings that hold none (the hooks of setup, above), made by the same code. The
  program lays it into the settings it gives the session.
- `mcp_servers` is an `mcpServers` map of Claude Code: the server setup registers.
- `env` are the variables the session gets: the memory of Claude Code off, as setup turns it off
  (the memory of setup, above).
- `min_claude_code` is the oldest Claude Code the plug runs in: `min_` and the name of the agent,
  its dashes as underscores.
- `present` is true when the settings of the user, those of `CLAUDE_CONFIG_DIR` or else of
  `~/.claude`, run Remember already, as the doctor reads them: its MCP server, or a hook of it at
  any event of its moment, one the user wrote by hand at an event setup does not use included. The
  program then gives the session `env` alone: the hooks and the server would run twice.
- The commands run the remember that printed them, at its path, as setup installs it; one `go run`
  built is refused. They name no home folder: the program sets `REMEMBER_HOME` in the environment of
  the session, which the hooks and the MCP server inherit, for any home other than `~/.remember`.
- Without `--json`, it prints the same object indented, for a person to read.

## The file of the server

`config.yaml` sits in the home folder. Absent or empty, the server runs with the values below,
which are its defaults: writing nothing is the same as writing them. A value the file leaves out,
or leaves empty, keeps its default; a provider it writes replaces the default of its name, its type
and its settings together, and the other defaults stay. A provider written in the file therefore
restates its `type`: `claude: { base_url: … }` alone names no type, and is refused. The file is one
YAML document, without tags or aliases; a key the server does not know is refused at start, with
its line. The file never holds a secret: a key of a provider is given to
`remember provider key <provider>`, which reads it on its input and keeps it sealed (below).

```yaml
providers: # a name of your choice → a type and its settings
  claude:
    type: claude-code # runs `claude` in print mode, under the account of the server
    base_url: '' # empty: what the settings of Claude Code say
  local:
    type: onnx # runs the embedding model inside the server

models: # the two roles, named in our vocabulary
  fast: { provider: claude, model: haiku } # rewrites a message into searches
  strong: { provider: claude, model: sonnet } # selects the recall, writes the journal and the end of a session

embedding:
  provider: local
  model: bge-m3

network:
  mode: off # off | mtls | cloudflare
  address: ':7444'
  public_url: ''
```

- **Providers** are named; each has a `type`, which an implementation registered (architecture.md),
  and the settings of that type. A type no implementation registered is refused at start, with the
  known types. `claude-code` is the one type of language model today, `onnx` the one type of
  embedder.
- **The name of a provider** is 1 to 64 lowercase letters, digits, `-` and `_`, starting with a
  letter or a digit (`^[a-z0-9][a-z0-9_-]{0,63}$`): it names the file of its key in
  `server/secrets/`, where any other name could reach outside the folder or collide with another.
  Another name is refused at start with its line, never quoted: a key pasted in the wrong place
  could be that name.
- **Models** are roles, never the names of a provider's models: `fast` and `strong` stay what they
  are whatever runs them. A role names its provider and the model of that provider; for
  `claude-code`, an alias (`haiku`, `sonnet`) follows the latest version, a full model name pins one.
  Each request says how hard the model thinks, `low`, `medium` or `high`; one that does not thinks
  at the effort of its role, `low` for `fast` and `medium` for `strong`.
- **Embedding** names its provider and a model the server knows: `bge-m3`, downloaded on the first
  start from its pinned source and checked against its pinned checksum, with the ONNX Runtime
  library that runs it. Changing the model makes every vector of the old one useless: each vector
  keeps the name of its model, the server makes them again in the background, and a search uses the
  words alone for what is not made yet.
- **`onnx`** runs bge-m3 inside the server, in the ONNX export of its repository at full precision
  (fp32): about 2.5 GB downloaded once, 2.3 GB kept in `server/downloads/`, and 1.6 GB of memory
  once loaded, with ONNX Runtime 1.32.0 from its NuGet package. Its one setting, `threads`, is how
  many threads embed a batch: half the cores, at most 4, without it. The server starts at once and
  loads the model in the background; until it is loaded, a search uses the words alone, and a
  download that fails is tried again a minute later, then twice as late each time, an hour at most;
  six hours when the source gave another file than the pinned one. ONNX Runtime is pinned for macOS
  on Apple silicon alone: elsewhere the server runs, says why its embedder never gets ready, and
  searches with the words alone. Its int8 export moves the vectors too far from fp32, and CoreML
  refuses the dynamic shapes of the model, so neither is used (the doc of `internal/embedding/onnx`
  gives the numbers).
- **The network**: `off` listens on the Unix socket alone, for the server's own account; `mtls`
  serves the machines over TLS 1.3, each presenting a self-signed certificate of its own key, the
  key it registered at pairing, and the server one of its key, which the machines pin at pairing;
  `cloudflare` serves plain HTTP on the loopback for `cloudflared`, each request signed by the key
  of its machine: there, an address without a host means `127.0.0.1`, and a host off the loopback is
  refused. `public_url` is the https address the machines reach, which a pairing code carries:
  `mtls` and `cloudflare` refuse to start without it.
- The recall is measured one message at a time, as the server runs it, at low effort with Haiku for
  `fast` and Sonnet for `strong` ([memory.md](../memory.md)): another model or effort works, its
  quality unmeasured.

## The keys of the providers

A provider of type `claude-code` without a key runs Claude Code under the login and the settings of
the server's account; whether that is a subscription or a key of its own is the account's business.
With a key, the server runs it with that key alone, and with `base_url` when the file gives one: a
`base_url` in plain `http` to another machine than the server's is refused while a key is sealed
for its provider (`MODEL_UNAVAILABLE`), since the key would travel in clear.

- `remember provider key <provider>` reads the key on its input, never as an argument, and seals it
  with the key of the server (AES-GCM) into `server/secrets/`; `--remove` forgets it.
- A key is never logged, never returned, never written in clear, and reaches only the process of
  the provider, through its environment.
- The key of the server is 256 bits, made once in `server/key` (`0600`, in a `0700` folder) as the
  server starts. A key file open to others than its owner, or of another size, stops the server
  with its reason (`SERVER_KEY_EXPOSED`, `INVALID_SERVER_KEY`): a new key would leave every key
  sealed with the old one unable to open. Back it up with the rest of the home folder: a server
  that makes a new key while keys are sealed under a lost one warns in its log, with their count.
- Each key is sealed with AES-256-GCM in a file of its own, `server/secrets/<provider>` (`0600`),
  bound to the name of its provider: a file copied under the name of another provider does not
  open, nor one sealed under another key of the server (`UNSEALABLE`), and its key is given again.
- The name of a provider names its file: a provider has a key only when its name is lowercase
  letters, digits, `-` and `_`, a letter or a digit first, 64 at most (`INVALID_PROVIDER`). A key
  is read without the white space around it, and is text of 4096 bytes at most with no white space
  nor control character in it (`INVALID_KEY`); an empty input is refused (`EMPTY_KEY`).

## The credentials of the people

Each person may give the server their own credentials for the calls of a model it makes for their
work, so that the owner of the server does not pay for the work of the others: an API key of Claude
Code and, should their key be for a gateway, its base URL. The calls of a model for their work then
run with those (the variables of a model call, above), never with the server's own.

- `remember credentials set claude-code [--base-url <url>]` reads the key on its input, never as an
  argument: one line, not shown, from a terminal; the whole input otherwise. An empty input is
  refused (`EMPTY_KEY`), saying how to give a key. `--json` prints `{"changed": true}` or
  `{"changed": false}`: credentials the same as those kept, given from the same machine, write
  nothing but forget their failures, and let the work they held run at once.
  `remember credentials remove claude-code` forgets them, and the work of the person runs with the
  server's own again. `remember credentials` lists, per type of agent, whose credentials the work
  runs with, since when, the host of their base URL, never the key, and when and why they last
  failed. Each honours `REMEMBER_HOME`.
- The server seals them with the key of the server (AES-256-GCM), bound to the person and the type
  of the agent, in the table `person_credentials` of its database, one row per person and type,
  with the machine that gave them: a row moved to another person or type does not open. A key is
  never logged, never returned, never written in clear, and reaches only the process of claude,
  through its environment. Removing the machine that gave them (`remember users --remove-machine`)
  forgets them in the same unit of work, and the work of the person runs with the server's own
  again: a machine lost or given away no longer pays for it. Credentials that machine gives while
  it is removed are refused in the statement that would write them, as a request of no one the
  server knows (`UNAUTHENTICATED`).
- The key is checked as a key of a provider is (`INVALID_KEY`). The base URL, which the person
  chooses and the claude of the server connects to, must reach nothing the person could not reach
  themselves. It is `https`, never plain `http`, even to this machine (`BASE_URL_IN_CLEAR`). Its
  host is in ASCII, a name given in punycode (`xn--`), since claude maps other characters, such as
  full-width digits into digits (`INVALID_ARGUMENT`). Its host is neither `localhost`, a name under
  it, a name whose last label is a number in decimal, octal or hex, which claude reads as an IPv4
  address whatever the number, nor an address that is loopback, private (RFC 1918, `fc00::/7`),
  shared (`100.64.0.0/10`), link-local (`169.254.0.0/16`, `fe80::/10`), site-local (`fec0::/10`),
  unspecified (`0.0.0.0/8`, `::`), multicast, reserved (`240.0.0.0/4`, the broadcast included), of
  the protocols of the IETF (`192.0.0.0/24`), of benchmarks (`198.18.0.0/15`), of Teredo
  (`2001::/32`) or of a NAT64 local to a network (`64:ff9b:1::/48`) (`BASE_URL_REFUSED`). An IPv6
  address that carries an IPv4 address, mapped (`::ffff:0:0/96`), translated (`::ffff:0:0:0/96`),
  compatible (`::/96`), of NAT64 (`64:ff9b::/96`) or of 6to4 (`2002::/16`), is refused when that
  IPv4 address is. The loopback that a `base_url` of a provider may name is the owner's choice, and
  never applies to the people.
- A name is resolved by the resolver of the system, within 3 s, when the credentials are given and
  again before each call of a model with them. A name that resolves to any refused address is
  refused (`BASE_URL_REFUSED`), and so is the call, a failure of the credentials (below); a name
  that does not resolve is refused when given (`BASE_URL_UNRESOLVED`), and fails a call
  (`UNRESOLVED`). One range is refused written as an address, yet taken as the answer for a name:
  that of benchmarks, `198.18.0.0/15`, an IPv4 address alone. A proxy of fake IPs (Clash, Surge,
  sing-box in their fake-IP mode) answers every name there and connects to the name once a
  connection reaches the address it gave: a server behind one still reaches a gateway. Behind it,
  the server no longer sees where a name leads, which the rules of the proxy decide.
- What claude does once it connects is out of the server's reach. It resolves the name again on
  its own: a name whose answer changes between the two (DNS rebinding) is not caught. It may follow
  a redirect of the API (`307`, `308`) to another address, the server's networks included, which no
  check sees either.
- Credentials that fail hold the work of that person alone, and the work of the others goes on:
  the server records on their row when and why they failed, and the work of the person runs no
  claude with them for 1 minute, doubling at each failure in a row up to 1 hour, then tries again.
  They fail when the provider refuses them (`REFUSED`: a key or an account refused, no credit
  left), cannot be reached with them (`UNREACHABLE`), does not know the model at their base URL
  (`MODEL_NOT_FOUND`) or gives no answer within the timeout of the call (`TIMEOUT`: an API that
  hangs would hold, at each call, a place of the model the work of the others waits for), when
  they no longer open, sealed under a lost key of the server (`UNSEALABLE`), and when the host of
  their base URL no longer resolves (`UNRESOLVED`) or resolves to a refused address
  (`BASE_URL_REFUSED`). The failure of a call that began before their last failure is not counted:
  the hold of that failure covers the calls already running, which would each make it longer. The
  server never falls back on its own credentials. A call that works with them forgets their
  failures; credentials given, new or the same again, or removed, let the work they held run at
  once. `remember status` tells a failure, and `remember status --json` names it:
  `CREDENTIALS_REFUSED` for a refusal, `CREDENTIALS_FAILING` for any other, its code in
  `credentials_failure`.
- The server's own credentials, its key of the provider or the login of its account, fail alike,
  held in memory rather than on a row: the calls of a model with them run no claude for the same
  while, and the work that made them waits piece by piece, while the work of the people who gave
  their own credentials goes on. A call that works with them forgets their failures, and so do a
  key of the provider changed since and a restart of the server; a call that gets no answer in
  time is no failure of theirs, the owner's choice. A key of the provider that does not open under
  the key of the server fails the calls with them alike, without claude, until it is given again.
  What fails every call, a claude missing, too old or that does not start, a key of the server or
  files of the keys or of the credentials that cannot be read, holds the kind of work that met it,
  whoever it is for.

## The pairing codes and the keys of the machines

- A pairing code is used once and expires; it is never logged nor kept in clear: the server keeps a
  hash of it, and returns it once, over the Unix socket, to the administration that made it.
- The key of a machine (P-256) is made by `remember join`, a new one at each join, and never
  leaves the machine; the server keeps its public half. It is made in a folder of the join inside
  `client/`, and put in place (`0600`) once the server accepted it, before the pairing: until then
  the key and the pairing of the machine stay as they were.
- In `mtls`, only the public key of a certificate counts, on both sides: no chain, date, name or
  self-signature is checked, while TLS checks that each side holds the private half of its key. A
  machine pins the SHA-256 of the key of the server, which its pairing code carries. The server lets
  in a machine whose key it knows, checked again at every request, so that a machine removed is
  refused at its next one; a key it does not know only while a pairing code is pending, to pair it
  and nothing else. A refusal reveals its form alone: the alert of a handshake tells whether the
  server takes a key, even before the client proves it holds it, and 401 or 503 whether a request
  was refused or could not be identified then.
- `remember join` sends the code only to a server that holds the key the code pins, and once the
  server accepted the key of the machine, keeps the pairing in `client/pairing.json` (`0600`, in a
  `0700` folder), written whole in place of any before: the address of the server, its mode, the
  fingerprint of its key, the machine and the person the server answered. Every command reads it:
  with it, the command reaches that server, presenting the key of the machine; without it, the
  server of the machine itself, over its Unix socket, which a process of another user may not serve
  (`FOREIGN_SERVER`), and which a home too long for it cannot reach (`INVALID_HOME`). A pairing of
  another user, or that others than its owner can write, is refused (`PAIRING_EXPOSED`), as one the
  client cannot read (`INVALID_PAIRING`); the client speaks `mtls` alone (`UNSUPPORTED_MODE`).
