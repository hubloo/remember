package machine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/hubloo/remember/internal/agent"
)

func plugCommand(deps Deps) *cobra.Command {
	var asJSON bool
	names := agentNames(deps.Agents)
	cmd := &cobra.Command{
		Use:   "plug <agent>",
		Short: "Print what a program that starts the sessions of a coding agent (" + strings.Join(names, ", ") + ") gives each one for Remember",
		Long: "Print what a program that starts the sessions of a coding agent itself, such as an app that drives agents, " +
			"gives each session for Remember to run in it, in place of setup and without writing any file: whether the " +
			"settings of the user run Remember already (present), the hooks and the MCP servers of Remember in the " +
			"agent's own format, and the variables of the environment of the session. Their commands run this very " +
			"remember; the program sets REMEMBER_HOME in the environment of the session for the home of a person other " +
			"than the default. It prints JSON, indented for a person to read, or on one line with --json.",
		Args:      cobra.ExactArgs(1),
		ValidArgs: names,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			a, err := openAgent(deps.Agents, cfg.Home, args[0])
			if err != nil {
				return err
			}
			program, err := thisProgram(deps.program, "ask that one for the plug")
			if err != nil {
				return err
			}
			p, err := a.Plug(cmd.Context(), agent.PlugOptions{Program: program})
			if err != nil {
				return settingsError("read the settings of "+a.Name(), err)
			}
			return writeJSON(cmd.OutOrStdout(), plugAnswer{agent: a.Name(), plug: p}, !asJSON)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print it on one line, for a program")
	return cmd
}

// plugAnswer is what plug prints for a host, its members in this order: present, hooks (the hooks
// object of the settings of the agent), mcp_servers (its map of MCP servers), env, then the oldest
// version of the agent the plug runs in, under min_ and the name of the agent in snake case:
// min_claude_code. Its names never change: a host reads them.
type plugAnswer struct {
	agent string
	plug  agent.Plug
}

func (a plugAnswer) MarshalJSON() ([]byte, error) {
	members := []struct {
		key   string
		value any
	}{
		{"present", a.plug.Present},
		{"hooks", a.plug.Hooks},
		{"mcp_servers", a.plug.Servers},
		{"env", a.plug.Env},
		{"min_" + strings.ReplaceAll(a.agent, "-", "_"), a.plug.Minimum},
	}
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	b.WriteByte('{')
	for i, m := range members {
		if i > 0 {
			b.WriteByte(',')
		}
		// Each value ends with the newline of Encode, which the encoder of the answer compacts.
		if err := encoder.Encode(m.key); err != nil {
			return nil, fmt.Errorf("write %s: %w", m.key, err)
		}
		b.WriteByte(':')
		if err := encoder.Encode(m.value); err != nil {
			return nil, fmt.Errorf("write %s: %w", m.key, err)
		}
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}
