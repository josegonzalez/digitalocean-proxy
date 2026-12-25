package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/josegonzalez/cli-skeleton/command"
	"github.com/mitchellh/cli"
)

const invalid = "keys:\n  - {name: a, key_env: K, token_env: T, firewall: {max: 1}, projects: {}}\n"

// testMeta returns a Meta whose output is captured by the returned ui.
func testMeta() (command.Meta, *cli.MockUi) {
	ui := cli.NewMockUi()
	meta := command.NewMeta(context.Background(), "digitalocean-proxy", "test")
	meta.Ui = ui
	return *meta, ui
}

// files returns a readFile that serves the given contents by path.
func files(contents map[string]string) func(string) ([]byte, error) {
	return func(path string) ([]byte, error) {
		data, ok := contents[path]
		if !ok {
			return noFile(path)
		}
		return []byte(data), nil
	}
}

// validate runs the validate command and returns its exit code and output.
func validate(getenv func(string) string, readFile func(string) ([]byte, error), args ...string) (code int, stdout, uiOut, uiErr string) {
	meta, ui := testMeta()
	var out bytes.Buffer
	c := &ValidateCommand{Meta: meta, Stdout: &out, Getenv: getenv, ReadFile: readFile}
	code = c.Run(args)
	return code, out.String(), ui.OutputWriter.String(), ui.ErrorWriter.String()
}

func noEnv(string) string { return "" }

func TestValidateText(t *testing.T) {
	t.Run("valid, no variables set", func(t *testing.T) {
		code, _, out, errOut := validate(noEnv, files(map[string]string{DefaultConfigPath: valid}))
		if code != 0 || !strings.Contains(out, DefaultConfigPath+" is valid") || errOut != "" {
			t.Fatalf("code %d out %q err %q", code, out, errOut)
		}
	})
	t.Run("invalid lists every problem", func(t *testing.T) {
		code, _, out, errOut := validate(noEnv, files(map[string]string{"x.yml": invalid}), "--config", "x.yml")
		if code != 1 || out != "" {
			t.Fatalf("code %d out %q", code, out)
		}
		for _, want := range []string{"x.yml is not valid:", "keys[0].firewall: unknown field", "keys[0].projects.max: is required"} {
			if !strings.Contains(errOut, want) {
				t.Errorf("stderr lacks %q:\n%s", want, errOut)
			}
		}
	})
	t.Run("config from the variable", func(t *testing.T) {
		code, _, out, _ := validate(env(valid), noFile)
		if code != 0 || !strings.Contains(out, ConfigEnv+" is valid") {
			t.Fatalf("code %d out %q", code, out)
		}
	})
	t.Run("variable and explicit flag", func(t *testing.T) {
		code, _, _, errOut := validate(env(valid), noFile, "--config", "x.yml")
		if code != 1 || !strings.Contains(errOut, ConfigEnv) || !strings.Contains(errOut, "--config") {
			t.Fatalf("code %d err %q", code, errOut)
		}
	})
	t.Run("missing file", func(t *testing.T) {
		code, _, _, errOut := validate(noEnv, noFile)
		if code != 1 || !strings.Contains(errOut, "reading config") {
			t.Fatalf("code %d err %q", code, errOut)
		}
	})
}

func TestValidateEnv(t *testing.T) {
	read := files(map[string]string{DefaultConfigPath: valid})
	t.Run("variables set", func(t *testing.T) {
		if code, _, _, errOut := validate(env(""), read, "--env"); code != 0 {
			t.Fatalf("code %d err %q", code, errOut)
		}
	})
	t.Run("variables missing", func(t *testing.T) {
		code, _, _, errOut := validate(noEnv, read, "--env")
		if code != 1 {
			t.Fatalf("code %d", code)
		}
		for _, want := range []string{"keys[0].key_env: environment variable K is missing or empty", "keys[0].token_env: environment variable T is missing or empty"} {
			if !strings.Contains(errOut, want) {
				t.Errorf("stderr lacks %q:\n%s", want, errOut)
			}
		}
	})
}

func TestValidateJSON(t *testing.T) {
	type report struct {
		Valid    bool `json:"valid"`
		Problems []struct {
			Path    string `json:"path"`
			Message string `json:"message"`
		} `json:"problems"`
	}
	decode := func(t *testing.T, stdout string) report {
		t.Helper()
		var r report
		if err := json.Unmarshal([]byte(stdout), &r); err != nil {
			t.Fatalf("%v: %q", err, stdout)
		}
		return r
	}
	t.Run("valid", func(t *testing.T) {
		code, stdout, out, errOut := validate(noEnv, files(map[string]string{DefaultConfigPath: valid}), "--format", "json")
		if code != 0 || out != "" || errOut != "" {
			t.Fatalf("code %d out %q err %q", code, out, errOut)
		}
		if r := decode(t, stdout); !r.Valid || r.Problems == nil || len(r.Problems) != 0 {
			t.Errorf("report %+v from %q", r, stdout)
		}
	})
	t.Run("invalid", func(t *testing.T) {
		code, stdout, _, errOut := validate(noEnv, files(map[string]string{DefaultConfigPath: invalid}), "--format", "json")
		if code != 1 || errOut != "" {
			t.Fatalf("code %d err %q", code, errOut)
		}
		r := decode(t, stdout)
		if r.Valid || len(r.Problems) != 2 || r.Problems[0].Path != "keys[0].firewall" || r.Problems[0].Message != "unknown field" || r.Problems[1].Path != "keys[0].projects.max" {
			t.Errorf("report %+v", r)
		}
	})
	t.Run("missing file", func(t *testing.T) {
		code, stdout, _, _ := validate(noEnv, noFile, "--format", "json")
		r := decode(t, stdout)
		if code != 1 || r.Valid || len(r.Problems) != 1 || r.Problems[0].Path != "" || !strings.Contains(r.Problems[0].Message, "reading config") {
			t.Errorf("code %d report %+v", code, r)
		}
	})
}

func TestValidateBadFormat(t *testing.T) {
	code, stdout, _, errOut := validate(noEnv, files(map[string]string{DefaultConfigPath: valid}), "--format", "xml")
	if code != command.ExitCodeUsage || stdout != "" || !strings.Contains(errOut, `invalid --format "xml"`) {
		t.Fatalf("code %d stdout %q err %q", code, stdout, errOut)
	}
}
