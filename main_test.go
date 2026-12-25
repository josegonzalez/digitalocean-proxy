package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/josegonzalez/cli-skeleton/command"
)

func TestCommands(t *testing.T) {
	cmds := Commands(context.Background(), command.Meta{})
	for _, name := range []string{"generate", "schema", "scopes", "server", "validate", "version"} {
		factory, ok := cmds[name]
		if !ok {
			t.Fatalf("command %q is not registered", name)
		}
		if _, err := factory(); err != nil {
			t.Fatalf("command %q: %v", name, err)
		}
	}
	if len(cmds) != 6 {
		t.Errorf("%d commands registered, want 6", len(cmds))
	}
}

func TestRun(t *testing.T) {
	if code := Run([]string{"version"}); code != 0 {
		t.Errorf("version exited %d", code)
	}
	if code := Run([]string{"nope"}); code == 0 {
		t.Error("an unknown command exited 0")
	}
	t.Setenv("DIGITALOCEAN_PROXY_CONFIG", "")
	if code := Run([]string{"server", "--config", "does-not-exist.yml"}); code == 0 {
		t.Error("server with a missing config exited 0")
	}
	if code := Run([]string{"validate", "--config", "digitalocean-proxy.example.yml"}); code != 0 {
		t.Errorf("validate of the example config exited %d", code)
	}
	if code := Run([]string{"validate", "--config", "does-not-exist.yml"}); code == 0 {
		t.Error("validate with a missing config exited 0")
	}
	if code := Run([]string{"scopes", "--config", "digitalocean-proxy.example.yml"}); code != 0 {
		t.Errorf("scopes of the example config exited %d", code)
	}
	// generate asks questions, and --no-input says it can't.
	if code := Run([]string{"generate", "--no-input"}); code == 0 {
		t.Error("generate with --no-input exited 0")
	}
	if code := Run([]string{"schema", "--output", filepath.Join(t.TempDir(), "schema.json")}); code != 0 {
		t.Errorf("schema exited %d", code)
	}
}
