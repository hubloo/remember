package machine

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore/file"
	"github.com/hubloo/remember/internal/mcp"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/project/gitcli"
)

// localServer names the server of this machine, which a machine paired with none reaches.
const localServer = "the server of this machine"

// openClient returns the client of the server this machine reaches, and how a command names that
// server: the one it is paired with, or the server of this machine.
func openClient(home config.Home) (client.Client, string, error) {
	server := localServer
	p, err := client.ReadPairing(home.ClientDir())
	switch {
	case err == nil:
		server = "the server at " + p.Server
	case !errors.Is(err, client.ErrNotPaired):
		return nil, "", serverError(err, "the server this machine is paired with")
	}
	c, err := client.New(home, file.New(home.ClientDir()))
	if err != nil {
		return nil, "", serverError(err, server)
	}
	return c, server, nil
}

// openMemory returns the memory of the person this machine acts for, as the tools read and write
// it, and how a command names its server.
func openMemory(home config.Home) (mcp.Memory, string, error) {
	c, server, err := openClient(home)
	if err != nil {
		return nil, "", err
	}
	return client.NewMemory(c), server, nil
}

// currentProject returns the project of the working folder.
func currentProject(ctx context.Context) (project.Project, error) {
	dir, err := os.Getwd()
	if err != nil {
		return project.Project{}, fmt.Errorf("read the working folder: %w", err)
	}
	identifier, err := project.NewHomeIdentifier(gitcli.New())
	if err != nil {
		return project.Project{}, err
	}
	p, err := identifier.Identify(ctx, dir)
	if err != nil {
		return project.Project{}, fmt.Errorf("read the project of the working folder: %w", err)
	}
	return p, nil
}
