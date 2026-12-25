package main

import (
	"context"
	"testing"

	"github.com/josegonzalez/cli-skeleton/command"
)

func TestCommands(t *testing.T) {
	cmds := Commands(context.Background(), command.Meta{})
	for _, name := range []string{"server", "version"} {
		factory, ok := cmds[name]
		if !ok {
			t.Fatalf("command %q is not registered", name)
		}
		if _, err := factory(); err != nil {
			t.Fatalf("command %q: %v", name, err)
		}
	}
	if len(cmds) != 2 {
		t.Errorf("%d commands registered, want 2", len(cmds))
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
}
