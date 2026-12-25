package commands

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/josegonzalez/cli-skeleton/command"
)

// lines is a reader that returns one line per Read. MockUi.Ask makes a new
// buffered reader on every call, which would swallow the following answers
// of a plain reader.
type lines struct {
	rest []string
}

func (l *lines) Read(p []byte) (int, error) {
	if len(l.rest) == 0 {
		return 0, io.EOF
	}
	n := copy(p, l.rest[0]+"\n")
	l.rest = l.rest[1:]
	return n, nil
}

// generated is the outcome of a run of the generate command.
type generated struct {
	code    int
	out     string
	errOut  string
	written map[string]string
	unread  []string
}

// generator is a generate command with everything around it faked.
type generator struct {
	files     map[string]string
	readErr   error
	env       map[string]string
	canPrompt bool
	http      *http.Client
}

func newGenerator() *generator {
	return &generator{files: map[string]string{}, env: map[string]string{}, canPrompt: true}
}

func (g *generator) run(answers []string, args ...string) generated {
	meta, ui := testMeta()
	input := &lines{rest: answers}
	ui.InputReader = input
	res := generated{written: map[string]string{}}
	c := &GenerateCommand{
		Meta:      meta,
		CanPrompt: func() bool { return g.canPrompt },
		Getenv:    func(name string) string { return g.env[name] },
		ReadFile: func(path string) ([]byte, error) {
			if g.readErr != nil {
				return nil, g.readErr
			}
			data, ok := g.files[path]
			if !ok {
				return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
			}
			return []byte(data), nil
		},
		WriteFile: func(path string, data []byte) error {
			res.written[path] = string(data)
			return nil
		},
		HTTP: g.http,
	}
	res.code = c.Run(args)
	res.out, res.errOut, res.unread = ui.OutputWriter.String(), ui.ErrorWriter.String(), input.rest
	return res
}

// topAnswers keeps the three top-level defaults of a new config.
var topAnswers = []string{"", "", ""}

// firewallKey answers the questions of a key that only allows firewalls.
func firewallKey(name, audit string) []string {
	answers := []string{name, "", "", audit, "", "n", "n", "y", "2"}
	for i := 0; i < 10; i++ {
		answers = append(answers, "n")
	}
	return append(answers, "n") // Add another key?
}

func answers(parts ...[]string) []string {
	var out []string
	for _, part := range parts {
		out = append(out, part...)
	}
	return out
}

const generatedConfig = `# yaml-language-server: $schema=https://raw.githubusercontent.com/josegonzalez/digitalocean-proxy/main/schema.json
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    firewalls: {max: 2}
`

func TestGenerateNewFile(t *testing.T) {
	res := newGenerator().run(answers(topAnswers, firewallKey("agent-1", ""), []string{"y"}))
	if res.code != 0 || len(res.unread) != 0 {
		t.Fatalf("code %d unread %q err %q", res.code, res.unread, res.errOut)
	}
	if got := res.written[DefaultConfigPath]; got != generatedConfig {
		t.Fatalf("written\n got:\n%s\nwant:\n%s", got, generatedConfig)
	}
	for _, want := range []string{
		"\n  - name: agent-1\n    key_env:", // shown before the confirmation, indented by 2
		"Wrote digitalocean-proxy.yml.",
		"Scopes for the DigitalOcean token of agent-1:\n  account:read\n",
		"  firewall:create\n",
		"Environment variables to set for agent-1:\n  DIGITALOCEAN_PROXY_KEY_AGENT_1  the value the agent sends as its token\n  DO_TOKEN_AGENT_1  the DigitalOcean token with the scopes above\n",
		"Check the config with:\n  digitalocean-proxy validate --config digitalocean-proxy.yml\n",
		"Lookups are off: DO_TOKEN_AGENT_1 is not set",
	} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}
	if strings.Contains(res.errOut, "audit mode") || strings.Contains(res.errOut, ConfigEnv) {
		t.Errorf("unexpected warning: %q", res.errOut)
	}
}

func TestGenerateOtherPath(t *testing.T) {
	res := newGenerator().run(answers(topAnswers, firewallKey("agent-1", ""), []string{"y"}), "--config", "etc/proxy.yml")
	if res.code != 0 || res.written["etc/proxy.yml"] != generatedConfig || !strings.Contains(res.out, "validate --config etc/proxy.yml") {
		t.Fatalf("code %d written %q out %q", res.code, res.written, res.out)
	}
}

func TestGenerateAuditKeyWarns(t *testing.T) {
	res := newGenerator().run(answers(topAnswers, firewallKey("agent-1", "y"), []string{"y"}))
	if res.code != 0 || !strings.Contains(res.written[DefaultConfigPath], "audit: true") {
		t.Fatalf("code %d written %q", res.code, res.written)
	}
	if !strings.Contains(res.errOut, `key "agent-1" is in audit mode`) {
		t.Errorf("no audit warning: %q", res.errOut)
	}
}

func TestGenerateDeclinedWritesNothing(t *testing.T) {
	for _, answer := range []string{"n", ""} {
		res := newGenerator().run(answers(topAnswers, firewallKey("agent-1", ""), []string{answer}))
		if res.code != 0 || len(res.written) != 0 || !strings.Contains(res.out, "Nothing was written.") || strings.Contains(res.out, "Scopes for") {
			t.Fatalf("answer %q: code %d written %q out %q", answer, res.code, res.written, res.out)
		}
	}
}

func TestGenerateExistingFile(t *testing.T) {
	example, err := os.ReadFile("../digitalocean-proxy.example.yml")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("add a key", func(t *testing.T) {
		g := newGenerator()
		g.files[DefaultConfigPath] = string(example)
		res := g.run(answers([]string{""}, firewallKey("agent-2", ""), []string{"y"}))
		if res.code != 0 || len(res.unread) != 0 {
			t.Fatalf("code %d unread %q err %q", res.code, res.unread, res.errOut)
		}
		got := res.written[DefaultConfigPath]
		for _, want := range []string{
			"---\n# yaml-language-server: $schema=",
			"# upstream: https://api.digitalocean.com  # optional\n",
			"key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1 # value the agent sends as its token\n",
			"        s-1vcpu-2gb: {max: 1, regions: [nyc3], images: [ubuntu-24-04-x64]}\n",
			"    load_balancers: {max: 1, max_size_unit: 2, regions: [nyc3], types: [REGIONAL]}\n",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("the existing config lost %q:\n%s", want, got)
			}
		}
		last := "  - name: agent-2\n    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_2\n    token_env: DO_TOKEN_AGENT_2\n    firewalls: {max: 2}\n"
		if !strings.HasSuffix(got, last) {
			t.Errorf("the new key is not last:\n%s", got)
		}
		// The mock terminal prints questions on its output.
		if !strings.Contains(res.out, "digitalocean-proxy.yml exists. What now (add or overwrite or cancel) [add]:") {
			t.Errorf("prompt: %q", res.out)
		}
		if !strings.Contains(res.out, "Scopes for the DigitalOcean token of agent-2:") || strings.Contains(res.out, "token of agent-1:") {
			t.Errorf("scopes are not for the new key only:\n%s", res.out)
		}
	})
	t.Run("overwrite", func(t *testing.T) {
		g := newGenerator()
		g.files[DefaultConfigPath] = string(example)
		res := g.run(answers([]string{"overwrite"}, topAnswers, firewallKey("agent-1", ""), []string{"y"}))
		if res.code != 0 || res.written[DefaultConfigPath] != generatedConfig {
			t.Fatalf("code %d written %q err %q", res.code, res.written, res.errOut)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		g := newGenerator()
		g.files[DefaultConfigPath] = string(example)
		res := g.run([]string{"cancel"})
		if res.code != 0 || len(res.written) != 0 || !strings.Contains(res.out, "Nothing was written.") {
			t.Fatalf("code %d written %q out %q", res.code, res.written, res.out)
		}
	})
	t.Run("not valid, cancel by default", func(t *testing.T) {
		g := newGenerator()
		g.files[DefaultConfigPath] = invalid
		res := g.run([]string{"add", ""})
		if res.code != 0 || len(res.written) != 0 {
			t.Fatalf("code %d written %q", res.code, res.written)
		}
		for _, want := range []string{"digitalocean-proxy.yml is not valid:", "keys[0].firewall: unknown field"} {
			if !strings.Contains(res.errOut, want) {
				t.Errorf("stderr lacks %q:\n%s", want, res.errOut)
			}
		}
		for _, want := range []string{"What now (overwrite or cancel) [cancel]:", `"add" is not one of overwrite, cancel.`} {
			if !strings.Contains(res.out, want) {
				t.Errorf("output lacks %q:\n%s", want, res.out)
			}
		}
	})
	t.Run("not valid, overwrite", func(t *testing.T) {
		g := newGenerator()
		g.files[DefaultConfigPath] = invalid
		res := g.run(answers([]string{"overwrite"}, topAnswers, firewallKey("agent-1", ""), []string{"y"}))
		if res.code != 0 || res.written[DefaultConfigPath] != generatedConfig {
			t.Fatalf("code %d written %q", res.code, res.written)
		}
	})
	t.Run("a file that can't be read", func(t *testing.T) {
		g := newGenerator()
		g.readErr = errors.New("permission denied")
		res := g.run(nil)
		if res.code != 1 || len(res.written) != 0 || !strings.Contains(res.errOut, "reading config: permission denied") {
			t.Fatalf("code %d err %q", res.code, res.errOut)
		}
	})
}

func TestGenerateNeedsATerminal(t *testing.T) {
	g := newGenerator()
	g.canPrompt = false
	res := g.run(nil)
	if res.code != command.ExitCodeUsage || len(res.written) != 0 || !strings.Contains(res.errOut, "generate asks questions, so it needs a terminal") {
		t.Fatalf("code %d err %q", res.code, res.errOut)
	}
}

func TestGenerateRunsOutOfAnswers(t *testing.T) {
	res := newGenerator().run(topAnswers)
	if res.code == 0 || len(res.written) != 0 {
		t.Fatalf("code %d written %q", res.code, res.written)
	}
}

func TestGenerateWarnsAboutTheConfigVariable(t *testing.T) {
	g := newGenerator()
	g.env[ConfigEnv] = valid
	res := g.run(answers(topAnswers, firewallKey("agent-1", ""), []string{"y"}))
	if res.code != 0 || res.written[DefaultConfigPath] != generatedConfig {
		t.Fatalf("code %d written %q", res.code, res.written)
	}
	want := ConfigEnv + " is set: server reads the config from it and not from digitalocean-proxy.yml. Unset it before running the validate command printed at the end."
	if !strings.Contains(res.errOut, want) {
		t.Errorf("no warning: %q", res.errOut)
	}
}

func TestGenerateLooksUpWithTheKeysToken(t *testing.T) {
	var token string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token = r.Header.Get("Authorization")
		switch {
		case r.URL.Path == "/v2/regions" && r.URL.Query().Get("page") == "1":
			fmt.Fprint(w, `{"regions": [{"slug": "nyc3"}]}`)
		case strings.HasSuffix(r.URL.Path, "/options"):
			fmt.Fprint(w, `{"options": {}}`)
		default:
			fmt.Fprint(w, `{}`)
		}
	}))
	defer srv.Close()
	g := newGenerator()
	g.http = srv.Client()
	g.env["DO_TOKEN_AGENT_1"] = "real-token"
	// A key that allows VPCs: nyc9 is refused, nyc3 is accepted.
	key := []string{"agent-1", "", "", "", "", "n", "n", "n", "y", "1", "nyc9", "nyc3"}
	for i := 0; i < 9; i++ {
		key = append(key, "n")
	}
	res := g.run(answers([]string{srv.URL, "", ""}, key, []string{"n", "y"}))
	if res.code != 0 || len(res.unread) != 0 {
		t.Fatalf("code %d unread %q err %q", res.code, res.unread, res.errOut)
	}
	if token != "Bearer real-token" {
		t.Errorf("token sent: %q", token)
	}
	for _, want := range []string{"Lookups are on:", `Unknown region "nyc9", closest: nyc3.`} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}
	if !strings.Contains(res.written[DefaultConfigPath], "vpcs: {max: 1, regions: [nyc3]}") {
		t.Errorf("written:\n%s", res.written[DefaultConfigPath])
	}
}

func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "digitalocean-proxy.yml")
	mode := func() os.FileMode {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode().Perm()
	}

	if err := WriteFileAtomic(path, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if got := mode(); got != 0o644 {
		t.Errorf("a new file has mode %o", got)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(path, []byte("two")); err != nil {
		t.Fatal(err)
	}
	if got := mode(); got != 0o600 {
		t.Errorf("the mode of the existing file changed to %o", got)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "two" {
		t.Fatalf("data %q err %v", data, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("%d files left in the directory, err %v", len(entries), err)
	}
	if err := WriteFileAtomic(filepath.Join(dir, "missing", "x.yml"), []byte("x")); err == nil {
		t.Error("a write into a missing directory did not fail")
	}
}

func TestGenerateWritesTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proxy.yml")
	meta, ui := testMeta()
	ui.InputReader = &lines{rest: answers(topAnswers, firewallKey("agent-1", ""), []string{"y"})}
	c := &GenerateCommand{Meta: meta, CanPrompt: func() bool { return true }, Getenv: noEnv}
	if code := c.Run([]string{"--config", path}); code != 0 {
		t.Fatalf("code %d err %q", code, ui.ErrorWriter.String())
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != generatedConfig {
		t.Fatalf("data %q err %v", data, err)
	}
	if code, _, out, errOut := validate(noEnv, os.ReadFile, "--config", path); code != 0 {
		t.Fatalf("the written config is not valid: %q %q", out, errOut)
	}
}
