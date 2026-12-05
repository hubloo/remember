// Command remember is a shared memory for coding agents, on every machine: `remember version`
// prints its version, its commit and the Go that built it.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/hubloo/remember/pkg/kit/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	program := cli.Program{
		Name:  "remember",
		Short: "A shared memory for your coding agents, on every machine",
	}
	code := program.Execute(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
