package app

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/secret"
	"github.com/hubloo/remember/internal/secret/sealed"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// providerCommand is `remember provider`, the providers of the models of the server.
func providerCommand(sys system) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "provider",
		Short: "Manage the providers of the models of the server",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(keyCommand(sys))
	return cmd
}

// keyCommand is `remember provider key <provider>`: it reads the key of a provider on its input,
// never as an argument, which the history of a shell keeps, and keeps it sealed with the key of
// the server, where the server reads it at its next call of the provider.
func keyCommand(sys system) *cobra.Command {
	var remove bool
	cmd := &cobra.Command{
		Use:   "key <provider>",
		Short: "Keep the key of a provider, read on the input, sealed on the server",
		Long: "Keep the key of a provider of the configuration, sealed with the key of the server.\n\n" +
			"The key is read on the input: a terminal reads one line without showing it. The server\n" +
			"runs the provider with it from its next call; --remove forgets it.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			provider := args[0]
			if err := secret.CheckProvider(provider); err != nil {
				return refused(err)
			}
			if remove {
				return removeKey(cmd, provider)
			}
			return setKey(cmd, sys, provider)
		},
	}
	cmd.Flags().BoolVar(&remove, "remove", false, "forget the key of the provider")
	return cmd
}

// setKey keeps the key the input gives as the key of provider, a provider of the configuration.
func setKey(cmd *cobra.Command, sys system, provider string) error {
	cfg, err := config.LoadServer()
	if err != nil {
		return refused(err)
	}
	if _, ok := cfg.Providers[provider]; !ok {
		// The name refused is never printed: a key pasted in its place would be.
		return refused(fmt.Errorf("%w: the configuration declares no provider of this name; its providers are %s",
			config.ErrUnknownProvider, strings.Join(cfg.Providers.Names(), ", ")))
	}
	key, err := readKey(cmd, sys, provider)
	if err != nil {
		return keyError(err)
	}
	keys, err := openKeys(cfg.Home)
	if err != nil {
		return err
	}
	if err := keys.Set(cmd.Context(), provider, key); err != nil {
		return keyError(fmt.Errorf("keep the key of %s: %w", provider, err))
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "The key of %s is kept, sealed: the server runs %s with it from its next call.\n",
		provider, provider)
	return nil
}

// removeKey forgets the key of provider, whether the configuration declares it or not.
func removeKey(cmd *cobra.Command, provider string) error {
	home, err := config.LoadHome()
	if err != nil {
		return refused(err)
	}
	keys, err := openKeys(home)
	if err != nil {
		return err
	}
	removed, err := keys.Remove(cmd.Context(), provider)
	if err != nil {
		return keyError(fmt.Errorf("forget the key of %s: %w", provider, err))
	}
	out := cmd.OutOrStdout()
	if !removed {
		_, _ = fmt.Fprintf(out, "No key of %s was kept.\n", provider)
		return nil
	}
	_, _ = fmt.Fprintf(out, "The key of %s is forgotten.\n", provider)
	return nil
}

// readKey reads the key of provider on the input of cmd: one line, not shown, from a terminal;
// the whole input otherwise.
func readKey(cmd *cobra.Command, sys system, provider string) (string, error) {
	in := cmd.InOrStdin()
	fd, ok := sys.terminal(in)
	if !ok {
		return secret.ReadKey(in) //nolint:wrapcheck // already says what is wrong, never the key
	}
	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "The key of %s (hidden): ", provider)
	line, err := sys.readHidden(fd)
	defer clear(line)
	_, _ = fmt.Fprintln(cmd.ErrOrStderr())
	if err != nil {
		return "", fmt.Errorf("read the key: %w", err)
	}
	key := strings.TrimSpace(string(line))
	if err := secret.CheckKey(key); err != nil {
		return "", err //nolint:wrapcheck // already says what is wrong, never the key
	}
	return key, nil
}

// openKeys returns the keys of the providers kept in home, made for its owner alone. They are the
// keys of the server of home, which listens on its socket: a home whose socket does not fit, where
// no server runs, is refused before anything is made.
func openKeys(home config.Home) (secret.Keys, error) {
	if err := home.CheckSocket(); err != nil {
		return nil, refused(err)
	}
	if err := home.Ensure(); err != nil {
		return nil, refused(err)
	}
	keys, err := sealed.New(sealed.Paths{Key: home.ServerKey(), Secrets: home.Secrets()})
	if err != nil {
		return nil, fmt.Errorf("open the keys of the providers: %w", err)
	}
	return keys, nil
}

// keyError ends the command with err and its exit code: refused for a key that is no key, a
// problem of the machine for a key of the server that cannot serve.
func keyError(err error) error {
	switch {
	case errors.Is(err, secret.ErrEmptyKey), errors.Is(err, secret.ErrInvalidKey), errors.Is(err, secret.ErrInvalidProvider):
		return refused(err)
	case errors.Is(err, secret.ErrServerKeyExposed), errors.Is(err, secret.ErrInvalidServerKey):
		return &cli.ExitError{Code: cli.ExitMachine, Err: err}
	}
	return err
}
