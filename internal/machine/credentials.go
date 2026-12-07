package machine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/secret"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// credentialsBound is how long a command of the credentials waits for the server: one request.
const credentialsBound = 10 * time.Second

// keyExample is how a key is given on the input, which a refusal of an empty one shows.
const keyExample = `printf %s "$ANTHROPIC_API_KEY" | remember credentials set claude-code`

func credentialsCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "credentials",
		Short: "List the credentials you gave the server for the calls of a model it makes for your work",
		Long: "List, for each type of agent the server takes credentials of, whether the calls of a model the " +
			"server makes for your work run with credentials you gave it or with its own: the host of their base " +
			"URL, since when, and when and why yours last failed. `remember credentials set` gives yours, " +
			"`remember credentials remove` forgets them, and so does removing the machine that gave them. " +
			"The server never gives a key back.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, server, err := credentialsClient()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), credentialsBound)
			defer cancel()
			listed, err := c.ListCredentials(ctx, &rememberv1.ListCredentialsRequest{})
			if err != nil {
				return credentialsError(err, server)
			}
			return writeCredentials(cmd.OutOrStdout(), listed.GetCredentials(), server)
		},
	}
	cmd.AddCommand(setCredentialsCommand(deps), removeCredentialsCommand())
	return cmd
}

func setCredentialsCommand(deps Deps) *cobra.Command {
	var (
		baseURL string
		asJSON  bool
	)
	cmd := &cobra.Command{
		Use:   "set <type>",
		Short: "Give the server your credentials for an agent, the key read on the input",
		Long: "Give the server your credentials for a type of agent, claude-code: the calls of a model the server " +
			"makes for your work run with them rather than with its own. The key is read on the input, never as " +
			"an argument, which the history of the shell keeps: a terminal reads one line without showing it, " +
			"anything else is read whole, such as " + keyExample + ". --base-url gives the address of the API " +
			"the key is for, in https, whose host the server resolves to none of the addresses of its own " +
			"networks. The server keeps them sealed, with this machine, whose removal forgets them, and never " +
			"gives the key back. Giving the same again tells the server they work again: your work they held " +
			"runs at once. Exits 2 when the server refuses them.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			agentType := args[0]
			if strings.TrimSpace(agentType) == "" {
				return refuse("give the type of the agent the credentials are for, such as claude-code")
			}
			c, server, err := credentialsClient()
			if err != nil {
				return err
			}
			key, err := readKey(cmd, deps, agentType)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), credentialsBound)
			defer cancel()
			set, err := c.SetCredentials(ctx, &rememberv1.SetCredentialsRequest{Type: agentType, Key: key, BaseUrl: baseURL})
			if err != nil {
				return credentialsError(err, server)
			}
			w := cmd.OutOrStdout()
			switch {
			case asJSON:
				return writeChanged(w, set.GetChanged())
			case set.GetChanged():
				return say(w, "The credentials of %s are kept by %s: the calls of a model it makes for your work run with them from now on.\n",
					shown(agentType), server)
			}
			return say(w, "The credentials of %s are already those kept by %s: nothing changed.\n", shown(agentType), server)
		},
	}
	cmd.Flags().StringVar(&baseURL, "base-url", "", "The address of the API the key is for, such as https://gateway.example.com: the default of the agent when empty")
	cmd.Flags().BoolVar(&asJSON, "json", false, `Print {"changed": true} or {"changed": false} alone`)
	return cmd
}

func removeCredentialsCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "remove <type>",
		Short: "Forget the credentials you gave the server for an agent",
		Long: "Forget the credentials you gave the server for a type of agent: the calls of a model it makes for " +
			"your work run with its own again.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			agentType := args[0]
			if strings.TrimSpace(agentType) == "" {
				return refuse("give the type of the agent the credentials are for, such as claude-code")
			}
			c, server, err := credentialsClient()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), credentialsBound)
			defer cancel()
			removed, err := c.RemoveCredentials(ctx, &rememberv1.RemoveCredentialsRequest{Type: agentType})
			if err != nil {
				return credentialsError(err, server)
			}
			w := cmd.OutOrStdout()
			switch {
			case asJSON:
				return writeChanged(w, removed.GetChanged())
			case removed.GetChanged():
				return say(w, "The credentials of %s are forgotten by %s: the calls of a model it makes for your work run with its own again.\n",
					shown(agentType), server)
			}
			return say(w, "No credentials of %s were kept by %s: nothing changed.\n", shown(agentType), server)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, `Print {"changed": true} or {"changed": false} alone`)
	return cmd
}

// credentialsClient returns the client of the server this machine reaches, from the home folder of
// the configuration, and how a command names that server.
func credentialsClient() (client.Client, string, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, "", err
	}
	return openClient(cfg.Home)
}

// readKey reads the key of the credentials on the input of cmd: one line, not shown, from a
// terminal; the whole input otherwise, as a pipe gives it. The key is never printed nor put in an
// error.
func readKey(cmd *cobra.Command, deps Deps, agentType string) (string, error) {
	in := cmd.InOrStdin()
	fd, ok := deps.terminalOf(in)
	if !ok {
		key, err := secret.ReadKey(in)
		if err != nil {
			return "", keyError(err)
		}
		return key, nil
	}
	if err := say(cmd.ErrOrStderr(), "The key of %s (hidden): ", shown(agentType)); err != nil {
		return "", err
	}
	line, err := deps.readHidden(fd)
	defer clear(line)
	// The newline the terminal did not echo.
	_ = say(cmd.ErrOrStderr(), "\n")
	if err != nil {
		return "", fmt.Errorf("read the key on the terminal: %w", err)
	}
	key := strings.TrimSpace(string(line))
	if err := secret.CheckKey(key); err != nil {
		return "", keyError(err)
	}
	return key, nil
}

// keyError refuses an input that holds no key, saying how to give one.
func keyError(err error) error {
	switch {
	case errors.Is(err, secret.ErrEmptyKey):
		return &cli.ExitError{Code: cli.ExitRefused, Err: fmt.Errorf(
			"%w: no key on the input; give it there, never as an argument: %s", secret.ErrEmptyKey, keyExample)}
	case errors.Is(err, secret.ErrInvalidKey):
		return &cli.ExitError{Code: cli.ExitRefused, Err: err}
	}
	return err
}

// credentialsError says why a call of the credentials failed: a server that does not know their
// routes runs a remember older than them.
func credentialsError(err error, server string) error {
	if errors.Is(err, client.ErrNotFound) {
		return &cli.ExitError{Code: cli.ExitRefused, Err: fmt.Errorf(
			"%s takes no credentials: it runs an older remember, update it: %w", server, printableError{err})}
	}
	return serverError(err, server)
}

// writeCredentials writes a line for each type of agent the server takes credentials of: whose
// credentials the calls of a model for the person run with, and when and why theirs failed.
func writeCredentials(w io.Writer, credentials []*rememberv1.CredentialsStatus, server string) error {
	if len(credentials) == 0 {
		return say(w, "None: %s takes credentials of no agent.\n", server)
	}
	width := 0
	for _, c := range credentials {
		width = max(width, utf8.RuneCountInString(shown(c.GetType())))
	}
	for _, c := range credentials {
		if err := say(w, "%-*s  %s\n", width, shown(c.GetType()), whoseCredentials(c)); err != nil {
			return err
		}
	}
	return nil
}

// whoseCredentials says whose credentials c tells the calls of a model for the person run with:
// the server's, or theirs, at the host of their base URL, since when, and when and why they last
// failed.
func whoseCredentials(c *rememberv1.CredentialsStatus) string {
	if !c.GetOwn() {
		return "the server's"
	}
	whose := "yours"
	if host := c.GetBaseUrlHost(); host != "" {
		whose += " at " + shown(host)
	}
	if c.GetSince() != nil {
		whose += " since " + minute(c.GetSince().AsTime())
	}
	if c.GetFailure() == "" {
		return whose
	}
	whose += ", failing"
	if c.GetFailedAt() != nil {
		whose += " since " + minute(c.GetFailedAt().AsTime())
	}
	return whose + ": " + failureOf(c.GetFailure())
}

// failureRefused is the failure of credentials the provider refused, as the server names it.
const failureRefused = "REFUSED"

// failures say each failure of credentials the server names.
var failures = map[string]string{
	failureRefused:     "refused by the provider",
	"UNREACHABLE":      "their API cannot be reached",
	"MODEL_NOT_FOUND":  "their API does not know the model",
	"TIMEOUT":          "their API gave no answer in time",
	"UNSEALABLE":       "they no longer open under the key of the server",
	"UNRESOLVED":       "the host of their base URL does not resolve",
	"BASE_URL_REFUSED": "their base URL leads to the networks of the server",
}

// failureOf says the failure code names, with its code: a code of a newer server is shown as it is.
func failureOf(code string) string {
	if says, ok := failures[code]; ok {
		return says + " (" + code + ")"
	}
	return shown(code)
}

// writeChanged writes whether a command changed the credentials, as one JSON object alone, for a
// script to read.
func writeChanged(w io.Writer, changed bool) error {
	return say(w, "{\"changed\": %t}\n", changed)
}

// minute writes t to the minute, in the time zone of the machine, as `remember users` does.
func minute(t time.Time) string {
	return t.Local().Format("2006-01-02 15:04")
}
