# Configuration

- Remember needs nothing set up: every setting has a default. A server with no configuration file
  runs its models through the Claude Code of its account and listens on its Unix socket alone.
- The environment and the configuration file are read only by `pkg/kit/config`: the environment
  into structs tagged `env:"…"`, the file into structs tagged `yaml:"…"`. A setting of the
  environment wins over the file.
- Every variable Remember reads starts with `REMEMBER_`: its hooks run in the shells of agents and
  projects, whose own variables must never change how it behaves. `PATH` is the one variable not
  starting with `REMEMBER_` that Remember writes: `remember install` copies the `PATH` of its shell
  into the job of the server, since launchd starts a job with `/usr/bin:/bin:/usr/sbin:/sbin` alone
  and the server runs `claude` for its models.

| Variable              | Default                                                 |
| --------------------- | ------------------------------------------------------- |
| `REMEMBER_HOME`       | `~/.remember`: the data of the server and of the client |
| `REMEMBER_LOG_LEVEL`  | `info`                                                  |
| `REMEMBER_LOG_PRETTY` | `false`                                                 |
| `REMEMBER_NETWORK`    | the `network.mode` of the file, `off` without one       |
| `REMEMBER_ADDRESS`    | the `network.address` of the file, `:7444` without one  |
| `REMEMBER_PUBLIC_URL` | the `network.public_url` of the file, empty without one |

## The home folder

Everything Remember keeps lives under its home folder, readable by its owner alone (`0700`). Its
path is absolute and short enough for the socket of the server to fit the 103 bytes of a Unix socket
path: one that breaks either is refused (`INVALID_HOME`).

| Path                   | What it holds                                                                            |
| ---------------------- | ---------------------------------------------------------------------------------------- |
| `config.yaml`          | the configuration of the server, optional (below)                                        |
| `server/remember.db`   | the memory of every person of the server (persistence.md)                                |
| `server/remember.sock` | the socket of the administration and of the clients of the server's own account          |
| `server/key`           | the key that seals the secrets of the server (`0600`)                                    |
| `server/secrets/`      | the keys of the providers, sealed with it                                                |
| `server/tls/`          | the key of the server (`0600`) and its self-signed certificate, in `mtls`                |
| `server/downloads/`    | the runtime and the models the server fetched, each checked against its pin              |
| `server/remember.log`  | the log of the server                                                                    |
| `client/`              | the pairing of this machine: the server, its pinned key, the key of the machine (`0600`) |
| `client/recaps/`       | the last recap of each project                                                           |
| `client/queue/`        | the queue of each session, until the server confirms it                                  |
| `client/hooks.log`     | the log of the hooks                                                                     |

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
- **Embedding** names its provider and a model the server knows: `bge-m3`, downloaded on the first
  start from its pinned source and checked against its pinned checksum, with the ONNX Runtime
  library that runs it. Changing the model makes every vector of the old one useless: each vector
  keeps the name of its model, the server makes them again in the background, and a search uses the
  words alone for what is not made yet.
- **The network**: `off` listens on the Unix socket alone, for the server's own account; `mtls`
  serves the machines over TLS 1.3, each presenting a self-signed certificate of its own key, the
  key it registered at pairing, and the server one of its key, which the machines pin at pairing;
  `cloudflare` serves plain HTTP on the loopback for `cloudflared`, each request signed by the key
  of its machine: there, an address without a host means `127.0.0.1`, and a host off the loopback is
  refused. `public_url` is the https address the machines reach, which a pairing code carries:
  `mtls` and `cloudflare` refuse to start without it.
- The recall is measured with Haiku for `fast` and Sonnet for `strong`: another model works, its
  quality unmeasured.

## The keys of the providers

A provider of type `claude-code` without a key runs Claude Code under the login and the settings of
the server's account; whether that is a subscription or a key of its own is the account's business.
With a key, the server runs it with that key, and with `base_url` when the file gives one.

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

## The pairing codes and the keys of the machines

- A pairing code is used once and expires; it is never logged nor kept in clear: the server keeps a
  hash of it, and returns it once, over the Unix socket, to the administration that made it.
- The key of a machine (P-256) is made by `remember join`, in `client/` (`0600`), and never leaves
  the machine; the server keeps its public half.
- In `mtls`, only the public key of a certificate counts, on both sides: no chain, date, name or
  self-signature is checked, while TLS checks that each side holds the private half of its key. A
  machine pins the SHA-256 of the key of the server, which its pairing code carries. The server lets
  in a machine whose key it knows, checked again at every request, so that a machine removed is
  refused at its next one; a key it does not know only while a pairing code is pending, to pair it
  and nothing else. A refusal reveals its form alone: the alert of a handshake tells whether the
  server takes a key, even before the client proves it holds it, and 401 or 503 whether a request
  was refused or could not be identified then.
