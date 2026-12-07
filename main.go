// Command remember is a shared memory for coding agents, on every machine. On the machine of the
// server, `remember serve` is its server, which `remember install` starts with the session of its
// account. On a machine where one codes, `remember join` pairs it with a server, `remember setup`
// plugs Remember into a coding agent, `remember plug` prints what a program that starts the
// sessions of an agent itself gives each one in place of setup, `remember status` tells whether
// the server answers, `remember credentials` gives the server the credentials the calls of a model
// for your work run with, `remember hook <moment>` is what the agent runs at each moment of a
// session, `remember mcp` serves the tools of the memory to a session of the agent, and
// `remember search`, `remember get`, `remember remember` and `remember forget` read and write the
// memory from the shell as the agent does. `remember doctor` says what is wrong with Remember on
// this machine, and how to fix it, and `remember version` prints its version, its commit and the
// Go that built it.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/claudecode"
	"github.com/hubloo/remember/internal/app"
	"github.com/hubloo/remember/internal/autostart"
	"github.com/hubloo/remember/internal/autostart/launchagent"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/doctor"
	doctorclaudecode "github.com/hubloo/remember/internal/doctor/claudecode"
	doctoronnx "github.com/hubloo/remember/internal/doctor/onnx"
	doctorsqlite "github.com/hubloo/remember/internal/doctor/sqlite"
	"github.com/hubloo/remember/internal/hook"
	"github.com/hubloo/remember/internal/keystore"
	keystorefile "github.com/hubloo/remember/internal/keystore/file"
	"github.com/hubloo/remember/internal/machine"
	"github.com/hubloo/remember/pkg/kit/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	program := cli.Program{
		Name:  "remember",
		Short: "A shared memory for your coding agents, on every machine",
		Commands: append(append(app.Commands(), machine.Commands(machine.Deps{Agents: []agent.New{claudecode.New}})...),
			doctor.Command(
				autostart.Module, launchagent.Module,
				fx.Provide(func(home config.Home) keystore.KeyStore { return keystorefile.NewReadOnly(home.ClientDir()) }),
				doctorclaudecode.Module, doctoronnx.Module, doctorsqlite.Module,
			),
			hook.Command(),
		),
	}
	code := program.Execute(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
