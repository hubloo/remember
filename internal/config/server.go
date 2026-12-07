package config

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/hubloo/remember/pkg/kit/config"
)

var (
	// ErrInvalidFile is returned for a config.yaml that is not YAML of the keys the server takes:
	// its message says the line and the column of what is wrong.
	ErrInvalidFile = config.ErrInvalidFile
	// ErrInvalidProvider is returned for a provider whose name cannot name the file of its key in
	// server/secrets/ (providerName), or that names no type. Loading says where the file writes
	// the provider, and never quotes a name it refuses: a key pasted in the wrong place could be
	// that name.
	ErrInvalidProvider = errors.New("INVALID_PROVIDER")
	// ErrUnknownProvider is returned for a role or the embedding naming a provider the
	// configuration does not declare.
	ErrUnknownProvider = errors.New("UNKNOWN_PROVIDER")
	// ErrInvalidNetwork is returned for a network mode the server does not know, an address that is
	// not host:port, or a public URL that is not an https URL.
	ErrInvalidNetwork = errors.New("INVALID_NETWORK")
	// ErrNoPublicURL is returned for a network mode that serves the machines without the public
	// URL a pairing code carries to them.
	ErrNoPublicURL = errors.New("NO_PUBLIC_URL")
)

// Server is the configuration of the server: its defaults, the file of its home over them, and the
// environment over the file. A value the file leaves out, or leaves empty, keeps its default.
type Server struct {
	Home Home
	Log  Log
	// Providers run the models.
	Providers Providers
	// Models are the roles of the language models.
	Models Models
	// Embedding turns a text into a vector.
	Embedding Embedding
	// Network is how the server serves the machines.
	Network Network
}

// Providers are the providers of models by the name the configuration gives them: those of the
// defaults, claude and local, and those of the file, each replacing a default of its name.
type Providers map[string]Provider

// Names are the names of the providers, sorted.
func (p Providers) Names() []string {
	return slices.Sorted(maps.Keys(p))
}

// Provider runs models. Its type names the implementation registered for it, which alone reads
// its settings and which refuses, at start, a type no implementation registered.
type Provider struct {
	// Type names the implementation: claude-code for a language model, onnx for an embedder.
	Type string
	// Settings are the other keys of the provider as the file writes them, for its implementation
	// to decode: base_url for claude-code.
	Settings config.Settings
}

// Models are the two roles of the language models, named in the vocabulary of Remember, never
// after the models of a provider: they stay what they are whatever runs them.
type Models struct {
	// Fast rewrites a message into searches.
	Fast Role `yaml:"fast"`
	// Strong selects the recall, writes the journal and the end of a session.
	Strong Role `yaml:"strong"`
}

// Role is what runs a role: a provider of the configuration, and a model of that provider.
type Role struct {
	// Provider names a provider of the configuration.
	Provider string `yaml:"provider"`
	// Model is a model of the provider; for claude-code, an alias (haiku) follows the latest
	// version, a full name pins one.
	Model string `yaml:"model"`
}

// Embedding is what turns a text into a vector: a provider of the configuration, and a model the
// server knows.
type Embedding struct {
	// Provider names a provider of the configuration.
	Provider string `yaml:"provider"`
	// Model is a model the server knows and downloads from its pinned source: bge-m3.
	Model string `yaml:"model"`
}

// NetworkMode is how the server serves the machines.
type NetworkMode string

// The modes of the network.
const (
	// NetworkOff listens on the Unix socket alone, for the server's own account.
	NetworkOff NetworkMode = "off"
	// NetworkMTLS serves the machines over TLS 1.3, each with the certificate it got at pairing.
	NetworkMTLS NetworkMode = "mtls"
	// NetworkCloudflare serves plain HTTP on the loopback for cloudflared, each request signed by
	// the key of its machine.
	NetworkCloudflare NetworkMode = "cloudflare"
)

// Network is how the server serves the machines.
type Network struct {
	// Mode is off, mtls or cloudflare.
	Mode NetworkMode `yaml:"mode"`
	// Address is where the server listens, host:port. In cloudflare it is on the loopback, and
	// LoadServer gives the one without a host 127.0.0.1.
	Address string `yaml:"address"`
	// PublicURL is the https address the machines reach the server at, which a pairing code
	// carries; a mode other than off needs one.
	PublicURL string `yaml:"public_url"`
}

// file is config.yaml.
type file struct {
	Providers map[config.Key]config.Typed `yaml:"providers"`
	Models    Models                      `yaml:"models"`
	Embedding Embedding                   `yaml:"embedding"`
	Network   Network                     `yaml:"network"`
}

// defaults are what the server runs with when config.yaml leaves a value out: the file of
// docs/conventions/config.md.
func defaults() Server {
	return Server{
		Providers: Providers{
			"claude": {Type: "claude-code"},
			"local":  {Type: "onnx"},
		},
		Models: Models{
			Fast:   Role{Provider: "claude", Model: "haiku"},
			Strong: Role{Provider: "claude", Model: "sonnet"},
		},
		Embedding: Embedding{Provider: "local", Model: "bge-m3"},
		Network:   Network{Mode: NetworkOff, Address: ":7444"},
	}
}

// LoadServer reads the configuration of the server: the environment, then the file of its home
// over the defaults and the environment over the file. It refuses a home whose socket the server
// could not listen on (Home.CheckSocket) and what Validate refuses, and creates nothing.
func LoadServer() (Server, error) {
	env, err := config.Load[environment]()
	if err != nil {
		return Server{}, err
	}
	return env.server()
}

// server is the configuration of the server the environment e gives, over the file of its home.
func (e environment) server() (Server, error) {
	client, err := e.client()
	if err != nil {
		return Server{}, err
	}
	if err := client.Home.CheckSocket(); err != nil {
		return Server{}, err
	}
	path := client.Home.ConfigFile()
	written, err := config.LoadFile[file](path)
	if err != nil {
		return Server{}, err
	}
	s, err := written.over(defaults(), path)
	if err != nil {
		return Server{}, err
	}
	s.Home, s.Log = client.Home, client.Log
	s.Network = Network{
		Mode:      cmp.Or(NetworkMode(e.Network), s.Network.Mode),
		Address:   cmp.Or(e.Address, s.Network.Address),
		PublicURL: cmp.Or(e.PublicURL, s.Network.PublicURL),
	}
	if err := s.Validate(); err != nil {
		return Server{}, err
	}
	s.Network = s.Network.local()
	return s, nil
}

// over is the configuration d with what the file at path writes over it: a value the file leaves
// empty keeps the one of d, and a provider of the file replaces the one of d of the same name, its
// type and its settings together. It refuses a provider check refuses, with where the file writes
// it.
func (f file) over(d Server, path string) (Server, error) {
	providers := maps.Clone(d.Providers)
	for _, key := range slices.SortedFunc(maps.Keys(f.Providers), config.Key.Compare) {
		p := Provider(f.Providers[key])
		if err := p.check(key.Name); err != nil {
			return Server{}, fmt.Errorf("%w: %s: %s %w", ErrInvalidProvider, path, key.Position(), err)
		}
		providers[key.Name] = p
	}
	return Server{
		Providers: providers,
		Models: Models{
			Fast:   f.Models.Fast.over(d.Models.Fast),
			Strong: f.Models.Strong.over(d.Models.Strong),
		},
		Embedding: Embedding{
			Provider: cmp.Or(f.Embedding.Provider, d.Embedding.Provider),
			Model:    cmp.Or(f.Embedding.Model, d.Embedding.Model),
		},
		Network: Network{
			Mode:      cmp.Or(f.Network.Mode, d.Network.Mode),
			Address:   cmp.Or(f.Network.Address, d.Network.Address),
			PublicURL: cmp.Or(f.Network.PublicURL, d.Network.PublicURL),
		},
	}, nil
}

// providerName is what a provider may be named: its name names the file of its key in
// server/secrets/.
var providerName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// check refuses the provider named name when its name cannot name the file of its key, without
// quoting it, or when it names no type.
func (p Provider) check(name string) error {
	if !providerName.MatchString(name) {
		return errors.New("a provider is named with 1 to 64 lowercase letters, digits, - and _, starting with a letter or a digit: its name names the file of its key in server/secrets/")
	}
	if p.Type == "" {
		return fmt.Errorf("the provider %q names no type", name)
	}
	return nil
}

// over is r over the default d.
func (r Role) over(d Role) Role {
	return Role{Provider: cmp.Or(r.Provider, d.Provider), Model: cmp.Or(r.Model, d.Model)}
}

// Validate refuses a provider check refuses, a role or the embedding naming a provider the
// configuration does not declare, and a network the server cannot serve. Whether an implementation
// registered the type of a provider, and takes its settings, is for the registry of that kind of
// provider to say, at start.
func (s Server) Validate() error {
	names := s.Providers.Names()
	for _, name := range names {
		if err := s.Providers[name].check(name); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidProvider, err)
		}
	}
	for _, use := range []struct{ key, provider string }{
		{"models.fast", s.Models.Fast.Provider},
		{"models.strong", s.Models.Strong.Provider},
		{"embedding", s.Embedding.Provider},
	} {
		if _, ok := s.Providers[use.provider]; !ok {
			return fmt.Errorf("%w: %s.provider names %s, which is not one of the providers: %s",
				ErrUnknownProvider, use.key, quoted(use.provider), strings.Join(names, ", "))
		}
	}
	return s.Network.validate()
}

// quoted is name quoted when a provider may be named so, and never a name no provider may have,
// which could be a key pasted in the wrong place.
func quoted(name string) string {
	if providerName.MatchString(name) {
		return strconv.Quote(name)
	}
	return "a name no provider may have"
}

// validate refuses a mode the server does not know, an address that is not host:port or, in
// cloudflare, off the loopback, a public URL that is not an https URL, and a mode serving the
// machines without one. It never quotes the
// public URL, which may carry what was not meant for a log.
func (n Network) validate() error {
	switch n.Mode {
	case NetworkOff, NetworkMTLS, NetworkCloudflare:
	default:
		return fmt.Errorf("%w: network.mode (REMEMBER_NETWORK) is %q, not off, mtls or cloudflare", ErrInvalidNetwork, n.Mode)
	}
	host, port, err := net.SplitHostPort(n.Address)
	if err != nil || !isPort(port) {
		return fmt.Errorf("%w: network.address (REMEMBER_ADDRESS) is %q, not host:port with a port from 0 to 65535", ErrInvalidNetwork, n.Address)
	}
	if n.Mode == NetworkCloudflare && host != "" && !isLoopback(host) {
		return fmt.Errorf("%w: network.address (REMEMBER_ADDRESS) is %q, off the loopback: cloudflare serves cloudflared on the same machine alone, at %s:<port>",
			ErrInvalidNetwork, n.Address, loopback)
	}
	if n.PublicURL != "" {
		if u, err := url.Parse(n.PublicURL); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			return fmt.Errorf("%w: network.public_url (REMEMBER_PUBLIC_URL) is not an https URL with a host and no credentials", ErrInvalidNetwork)
		}
	}
	if n.Mode != NetworkOff && n.PublicURL == "" {
		return fmt.Errorf("%w: network.mode %s needs network.public_url (REMEMBER_PUBLIC_URL), the https address the machines reach the server at, which a pairing code carries",
			ErrNoPublicURL, n.Mode)
	}
	return nil
}

// loopback is the host an address without one means in cloudflare.
const loopback = "127.0.0.1"

// local is n with the host an address without one means: 127.0.0.1 in cloudflare, which serves
// cloudflared on the same machine alone; every host in the other modes.
func (n Network) local() Network {
	host, port, err := net.SplitHostPort(n.Address)
	if n.Mode == NetworkCloudflare && err == nil && host == "" {
		n.Address = net.JoinHostPort(loopback, port)
	}
	return n
}

// isLoopback tells whether host is localhost or an IP of the loopback.
func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// isPort tells whether port is a decimal port, from 0 to 65535, written without a sign or a
// leading zero.
func isPort(port string) bool {
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && strconv.FormatUint(n, 10) == port
}
