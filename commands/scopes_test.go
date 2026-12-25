package commands

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/josegonzalez/cli-skeleton/command"
)

const twoKeys = `keys:
  - {name: a, key_env: K, token_env: T, firewalls: {max: 1}}
  - {name: b, key_env: K2, token_env: T2, audit: true, ssh_keys: {access: read}}
`

// scopes runs the scopes command and returns its exit code and output.
func scopes(getenv func(string) string, readFile func(string) ([]byte, error), args ...string) (code int, stdout, uiOut, uiErr string) {
	meta, ui := testMeta()
	var out bytes.Buffer
	c := &ScopesCommand{Meta: meta, Stdout: &out, Getenv: getenv, ReadFile: readFile}
	code = c.Run(args)
	return code, out.String(), ui.OutputWriter.String(), ui.ErrorWriter.String()
}

func TestScopesText(t *testing.T) {
	read := files(map[string]string{DefaultConfigPath: twoKeys})
	t.Run("every key", func(t *testing.T) {
		code, _, out, errOut := scopes(noEnv, read)
		if code != 0 {
			t.Fatalf("code %d err %q", code, errOut)
		}
		for _, want := range []string{"a:\n  account:read\n", "  firewall:create\n", "\n\nb:\n", "  ssh_key:read\n"} {
			if !strings.Contains(out, want) {
				t.Errorf("output lacks %q:\n%s", want, out)
			}
		}
		if strings.Contains(out, "ssh_key:create") {
			t.Errorf("a read-only section has a write scope:\n%s", out)
		}
		if !strings.Contains(errOut, `key "b" is in audit mode`) || strings.Contains(errOut, `key "a"`) {
			t.Errorf("audit warning: %q", errOut)
		}
	})
	t.Run("one key", func(t *testing.T) {
		code, _, out, errOut := scopes(noEnv, read, "--key", "a")
		if code != 0 || !strings.HasPrefix(out, "a:\n") || strings.Contains(out, "b:") || errOut != "" {
			t.Fatalf("code %d out %q err %q", code, out, errOut)
		}
	})
	t.Run("unknown key", func(t *testing.T) {
		code, _, out, errOut := scopes(noEnv, read, "--key", "nope")
		if code != command.ExitCodeUsage || strings.Contains(out, "account:read") || !strings.Contains(errOut, `no key named "nope"`) {
			t.Fatalf("code %d out %q err %q", code, out, errOut)
		}
	})
	t.Run("config from the variable", func(t *testing.T) {
		code, _, out, _ := scopes(env(valid), noFile)
		if code != 0 || !strings.HasPrefix(out, "a:\n") {
			t.Fatalf("code %d out %q", code, out)
		}
	})
	t.Run("invalid config", func(t *testing.T) {
		code, _, out, errOut := scopes(noEnv, files(map[string]string{DefaultConfigPath: invalid}))
		if code != 1 || out != "" || !strings.Contains(errOut, "is not valid:") || !strings.Contains(errOut, "keys[0].firewall: unknown field") {
			t.Fatalf("code %d out %q err %q", code, out, errOut)
		}
	})
	t.Run("missing file", func(t *testing.T) {
		code, _, out, errOut := scopes(noEnv, noFile)
		if code != 1 || out != "" || !strings.Contains(errOut, "reading config") {
			t.Fatalf("code %d out %q err %q", code, out, errOut)
		}
	})
}

func TestScopesJSON(t *testing.T) {
	code, stdout, out, errOut := scopes(noEnv, files(map[string]string{DefaultConfigPath: twoKeys}), "--format", "json")
	if code != 0 || out != "" {
		t.Fatalf("code %d out %q err %q", code, out, errOut)
	}
	var got []struct {
		Key    string   `json:"key"`
		Audit  bool     `json:"audit"`
		Scopes []string `json:"scopes"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v: %q", err, stdout)
	}
	if len(got) != 2 || got[0].Key != "a" || got[0].Audit || got[1].Key != "b" || !got[1].Audit {
		t.Fatalf("report %+v", got)
	}
	if strings.Join(got[1].Scopes, ",") != "account:read,actions:read,droplet:read,image:read,regions:read,sizes:read,snapshot:read,ssh_key:read" {
		t.Errorf("scopes of b: %v", got[1].Scopes)
	}
	if !strings.Contains(errOut, `key "b" is in audit mode`) {
		t.Errorf("audit warning: %q", errOut)
	}
}

func TestScopesBadFormat(t *testing.T) {
	code, stdout, _, errOut := scopes(noEnv, files(map[string]string{DefaultConfigPath: valid}), "--format", "xml")
	if code != command.ExitCodeUsage || stdout != "" || !strings.Contains(errOut, `invalid --format "xml"`) {
		t.Fatalf("code %d stdout %q err %q", code, stdout, errOut)
	}
}
