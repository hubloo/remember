package client_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/mcp"
	"github.com/hubloo/remember/internal/mcp/mcptest"
)

func TestMemoryKeepsTheContractOverTheUnixSocketInJSON(t *testing.T) {
	mcptest.Run(t, func(t *testing.T) mcp.Memory {
		home := newHome(t)
		serveSocket(t, home, newMemoryServer().handler())
		c, err := client.New(home, machineKeys(home))
		require.NoError(t, err)
		return client.NewMemory(c)
	})
}

func TestMemoryKeepsTheContractOverMutualTLSInProtobuf(t *testing.T) {
	mcptest.Run(t, func(t *testing.T) mcp.Memory {
		home := newHome(t)
		n := newNetwork(t, newMemoryServer().handler())
		n.pairHome(t, home)
		c, err := client.New(home, machineKeys(home), client.WithProtobuf())
		require.NoError(t, err)
		return client.NewMemory(c)
	})
}
