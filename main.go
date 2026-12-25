// Command digitalocean-proxy is a limiting proxy for the DigitalOcean API.
package main

import (
	"context"
	"os"

	"github.com/josegonzalez/cli-skeleton/command"
	"github.com/mitchellh/cli"

	"github.com/josegonzalez/digitalocean-proxy/commands"
)

// AppName is the name of the cli tool.
var AppName = "digitalocean-proxy"

// Version holds the version, set at build time.
var Version string

func main() {
	os.Exit(Run(os.Args[1:]))
}

// Run executes the specified command.
func Run(args []string) int {
	return command.Main(context.Background(), AppName, Version, args, Commands)
}

// Commands returns the implemented commands.
func Commands(_ context.Context, meta command.Meta) map[string]cli.CommandFactory {
	return map[string]cli.CommandFactory{
		"generate": func() (cli.Command, error) {
			return &commands.GenerateCommand{Meta: meta}, nil
		},
		"schema": func() (cli.Command, error) {
			return &commands.SchemaCommand{Meta: meta}, nil
		},
		"scopes": func() (cli.Command, error) {
			return &commands.ScopesCommand{Meta: meta}, nil
		},
		"server": func() (cli.Command, error) {
			return &commands.ServerCommand{Meta: meta}, nil
		},
		"validate": func() (cli.Command, error) {
			return &commands.ValidateCommand{Meta: meta}, nil
		},
		"version": func() (cli.Command, error) {
			return &command.VersionCommand{Meta: meta}, nil
		},
	}
}
