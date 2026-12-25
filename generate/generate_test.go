package generate

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/josegonzalez/digitalocean-proxy/config"
)

// fake answers questions from a script and records what was printed.
type fake struct {
	t       *testing.T
	answers []string
	asked   []string
	out     []string
	warned  []string
}

func (f *fake) Ask(query string) (string, error) {
	f.t.Helper()
	f.asked = append(f.asked, query)
	if len(f.answers) == 0 {
		f.t.Fatalf("no answer left for %q\nasked so far:\n%s", query, strings.Join(f.asked, "\n"))
	}
	answer := f.answers[0]
	f.answers = f.answers[1:]
	return answer, nil
}

func (f *fake) Output(message string) { f.out = append(f.out, message) }
func (f *fake) Warn(message string)   { f.warned = append(f.warned, message) }

// printed reports whether a message containing text was printed.
func (f *fake) printed(text string) bool {
	return strings.Contains(strings.Join(f.out, "\n"), text)
}

// top answers the three top-level questions of a new config with defaults.
var top = []string{"", "", ""}

// key returns the answers for one key: its name, default variable names, no
// audit, no budget, and the given answers for each section it allows.
func key(name string, allowed map[string][]string) []string {
	return keyWith(name, "", "", allowed)
}

func keyWith(name, audit, budget string, allowed map[string][]string) []string {
	answers := []string{name, "", "", audit, budget}
	for _, s := range sections {
		fields, ok := allowed[s.name]
		if !ok {
			answers = append(answers, "n")
			continue
		}
		answers = append(append(answers, "y"), fields...)
	}
	return answers
}

func script(parts ...[]string) []string {
	var out []string
	for _, part := range parts {
		out = append(out, part...)
	}
	return out
}

var (
	done    = []string{"n"}
	another = []string{"y"}
)

// run generates a config from answers and fails when answers are left over.
func run(t *testing.T, opts Options, answers []string) (*Result, *fake, error) {
	t.Helper()
	ui := &fake{t: t, answers: answers}
	opts.UI = ui
	result, err := Run(context.Background(), opts)
	if err == nil && len(ui.answers) != 0 {
		t.Fatalf("%d answers were not asked for: %q", len(ui.answers), ui.answers)
	}
	return result, ui, err
}

func mustRun(t *testing.T, opts Options, answers []string) (*Result, *fake) {
	t.Helper()
	result, ui, err := run(t, opts, answers)
	if err != nil {
		t.Fatalf("Run: %v\nprinted:\n%s", err, strings.Join(ui.out, "\n"))
	}
	return result, ui
}

func TestNewConfigWithEverySection(t *testing.T) {
	answers := script(
		[]string{"https://api.example.com", "0.12", "30m"},
		keyWith("agent-1", "y", "40", map[string][]string{
			"droplets": {
				"3", "nyc3", "ubuntu-24-04-x64", "y",
				"s-1vcpu-1gb", "2", "", "",
				"s-1vcpu-2gb", "1", "nyc3, sfo3", "ubuntu-24-04-x64 12345",
				"",
			},
			"volumes": {
				"3", "nyc3",
				"50", "2", "",
				"100", "1", "sfo3",
				"",
				"nyc3", "150",
				"",
			},
			"firewalls":      {"2"},
			"vpcs":           {"2", "nyc3"},
			"domains":        {"1", "agents.example.com"},
			"reserved_ips":   {"1", "nyc3"},
			"ssh_keys":       {""},
			"tags":           {"write"},
			"load_balancers": {"1", "2", "nyc3", "REGIONAL,GLOBAL"},
			"projects":       {"2"},
			"snapshots":      {"2", "0"},
			"databases": {
				"1", "pg", "nyc3", "61440",
				"db-s-1vcpu-1gb", "2", "", "",
				"db-s-2vcpu-4gb", "1", "mysql", "sfo3",
				"",
			},
			"kubernetes": {"1", "nyc3", "y", "s-2vcpu-4gb", "3", ""},
		}),
		done,
	)
	result, _ := mustRun(t, Options{}, answers)
	want := `# yaml-language-server: $schema=https://raw.githubusercontent.com/josegonzalez/digitalocean-proxy/main/schema.json
upstream: https://api.example.com
volume_price_per_gb_usd: 0.12
pending_timeout: 30m
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    audit: true
    budget_monthly_usd: 40
    droplets:
      max: 3
      regions: [nyc3]
      images: [ubuntu-24-04-x64]
      backups: true
      sizes:
        s-1vcpu-1gb: {max: 2}
        s-1vcpu-2gb: {max: 1, regions: [nyc3, sfo3], images: [ubuntu-24-04-x64, "12345"]}
    volumes:
      max: 3
      regions: [nyc3]
      classes:
        - {max_size_gb: 50, max: 2}
        - {max_size_gb: 100, max: 1, regions: [sfo3]}
      region_limits:
        nyc3: {max_total_gb: 150}
    firewalls: {max: 2}
    vpcs: {max: 2, regions: [nyc3]}
    domains: {max: 1, names: [agents.example.com]}
    reserved_ips: {max: 1, regions: [nyc3]}
    ssh_keys: {access: read}
    tags: {access: write}
    load_balancers: {max: 1, max_size_unit: 2, regions: [nyc3], types: [REGIONAL, GLOBAL]}
    projects: {max: 2}
    snapshots: {max_droplet: 2, max_volume: 0}
    databases:
      max: 1
      engines: [pg]
      regions: [nyc3]
      max_storage_mib: 61440
      sizes:
        db-s-1vcpu-1gb: {max: 2}
        db-s-2vcpu-4gb: {max: 1, engines: [mysql], regions: [sfo3]}
    kubernetes:
      max: 1
      regions: [nyc3]
      ha: true
      node_sizes:
        s-2vcpu-4gb: {max: 3}
`
	if got := string(result.YAML); got != want {
		t.Errorf("YAML\n got:\n%s\nwant:\n%s", got, want)
	}
	if len(result.Keys) != 1 || result.Keys[0] != (Key{Name: "agent-1", KeyEnv: "DIGITALOCEAN_PROXY_KEY_AGENT_1", TokenEnv: "DO_TOKEN_AGENT_1"}) {
		t.Errorf("keys %+v", result.Keys)
	}
	k := result.Config.Keys[0]
	if !k.Audit || *k.BudgetMonthlyUSD != 40 || k.Droplets.Sizes["s-1vcpu-2gb"].Images[1] != "12345" || result.Config.PendingTimeout.Minutes() != 30 {
		t.Errorf("parsed config %+v", k)
	}
}

func TestMinimalConfig(t *testing.T) {
	result, ui := mustRun(t, Options{}, script(top, key("agent-1", map[string][]string{"firewalls": {"2"}}), done))
	want := `# yaml-language-server: $schema=https://raw.githubusercontent.com/josegonzalez/digitalocean-proxy/main/schema.json
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    firewalls: {max: 2}
`
	if got := string(result.YAML); got != want {
		t.Errorf("YAML\n got:\n%s\nwant:\n%s", got, want)
	}
	if !ui.printed("Lookups are off: DO_TOKEN_AGENT_1 is not set") {
		t.Errorf("no lookups line in %q", ui.out)
	}
	if got := ui.asked[4]; got != "Key name, used in logs:" && !strings.Contains(strings.Join(ui.asked, "\n"), "[DIGITALOCEAN_PROXY_KEY_AGENT_1]:") {
		t.Errorf("defaults are not shown: %q", ui.asked)
	}
}

func TestSeveralKeys(t *testing.T) {
	firewalls := map[string][]string{"firewalls": {"1"}}
	answers := script(top,
		key("agent-1", firewalls), another,
		// The name and both variable names of agent-1 are refused.
		[]string{"agent-1", "agent-2", "DIGITALOCEAN_PROXY_KEY_AGENT_1", "", "DO_TOKEN_AGENT_1", "", "", ""},
		key("x", firewalls)[5:], done,
	)
	result, ui := mustRun(t, Options{}, answers)
	if len(result.Config.Keys) != 2 || result.Keys[1] != (Key{Name: "agent-2", KeyEnv: "DIGITALOCEAN_PROXY_KEY_AGENT_2", TokenEnv: "DO_TOKEN_AGENT_2"}) {
		t.Fatalf("keys %+v", result.Keys)
	}
	for _, want := range []string{
		`Name "agent-1" is already used by another key.`,
		`Key_env "DIGITALOCEAN_PROXY_KEY_AGENT_1" is already used by another key.`,
		`Token_env "DO_TOKEN_AGENT_1" is already used by another key.`,
	} {
		if !ui.printed(want) {
			t.Errorf("not printed: %q in %q", want, ui.out)
		}
	}
}

func TestNamesThatLookLikeOtherTypes(t *testing.T) {
	firewalls := map[string][]string{"firewalls": {"1"}}
	result, _ := mustRun(t, Options{}, script(top, key("123", firewalls), another, key("true", firewalls), done))
	if result.Config.Keys[0].Name != "123" || result.Config.Keys[1].Name != "true" {
		t.Fatalf("names %q %q", result.Config.Keys[0].Name, result.Config.Keys[1].Name)
	}
	if !strings.Contains(string(result.YAML), `name: "123"`) || !strings.Contains(string(result.YAML), `name: "true"`) {
		t.Errorf("names are not quoted:\n%s", result.YAML)
	}
}

const existing = `---
# The team config.
keys:
  - name: agent-1
    key_env: K1 # sent by the agent
    token_env: T1
    firewalls: {max: 2}
`

func TestAddToExistingConfig(t *testing.T) {
	answers := script(
		// agent-1, K1 and T1 belong to the existing key.
		[]string{"agent-1", "agent-2", "K1", "K2", "T1", "T2", "", ""},
		key("x", map[string][]string{"projects": {"2"}})[5:], done,
	)
	result, ui := mustRun(t, Options{Existing: []byte(existing)}, answers)
	want := `---
# The team config.
keys:
  - name: agent-1
    key_env: K1 # sent by the agent
    token_env: T1
    firewalls: {max: 2}
  - name: agent-2
    key_env: K2
    token_env: T2
    projects: {max: 2}
`
	if got := string(result.YAML); got != want {
		t.Errorf("YAML\n got:\n%s\nwant:\n%s", got, want)
	}
	if len(result.Keys) != 1 || result.Keys[0].Name != "agent-2" {
		t.Errorf("new keys %+v", result.Keys)
	}
	for _, want := range []string{`Name "agent-1" is already used`, `Key_env "K1" is already used`, `Token_env "T1" is already used`} {
		if !ui.printed(want) {
			t.Errorf("not printed: %q in %q", want, ui.out)
		}
	}
	if strings.Contains(strings.Join(ui.asked, "\n"), "Upstream API") {
		t.Error("the top-level settings were asked for an existing config")
	}
}

func TestExistingConfigThatIsNotValid(t *testing.T) {
	_, _, err := run(t, Options{Existing: []byte("keys: []\n")}, nil)
	var problems config.Problems
	if !errors.As(err, &problems) {
		t.Fatalf("err %v", err)
	}
}

func TestBackstop(t *testing.T) {
	saved := parse
	defer func() { parse = saved }()
	parse = func([]byte) (*config.Config, error) {
		return nil, config.Problems{{Path: "keys[0].name", Message: "is wrong"}}
	}
	result, _, err := run(t, Options{}, script(top, key("agent-1", map[string][]string{"firewalls": {"2"}}), done))
	var problems config.Problems
	if result != nil || !errors.As(err, &problems) || problems[0].Path != "keys[0].name" {
		t.Fatalf("result %v err %v", result, err)
	}
}

func TestReasksUntilValid(t *testing.T) {
	cases := []struct {
		name    string
		answers []string
		reason  string
		yaml    string
	}{
		{
			"upstream without a scheme",
			script([]string{"api.example.com", "https://api.example.com", "", ""}, key("a", map[string][]string{"firewalls": {"1"}}), done),
			`"api.example.com" is not a URL with a scheme and a host.`, "upstream: https://api.example.com\n",
		},
		{
			"volume price of 0",
			script([]string{"", "0", "0.2", ""}, key("a", map[string][]string{"firewalls": {"1"}}), done),
			"Must be greater than 0.", "volume_price_per_gb_usd: 0.2\n",
		},
		{
			"pending timeout that is not a duration",
			script([]string{"", "", "soon", "-1h", "2h"}, key("a", map[string][]string{"firewalls": {"1"}}), done),
			`"soon" is not a positive duration such as 30m or 1h.`, "pending_timeout: 2h\n",
		},
		{
			"budget of 0",
			script(top, []string{"a", "", "", "", "0", "x", "25"}, key("a", map[string][]string{"firewalls": {"1"}})[5:], done),
			`"x" is not a number.`, "budget_monthly_usd: 25\n",
		},
		{
			"a key name is required",
			script(top, []string{""}, key("a", map[string][]string{"firewalls": {"1"}}), done),
			"A value is required.", "name: a\n",
		},
		{
			"a variable name with a dash",
			script(top, []string{"a", "MY-KEY", "MY_KEY", "", "", ""}, key("a", map[string][]string{"firewalls": {"1"}})[5:], done),
			`"MY-KEY" is not an environment variable name.`, "key_env: MY_KEY\n",
		},
		{
			"a cap below its minimum",
			script(top, key("a", map[string][]string{"firewalls": {"-1", "many", "1"}}), done),
			"Must be at least 0.", "firewalls: {max: 1}\n",
		},
		{
			"yes or no",
			script(top, []string{"a", "", "", "maybe", ""}, key("a", map[string][]string{"firewalls": {"1"}})[4:], done),
			"Answer y or n.", "firewalls: {max: 1}\n",
		},
		{
			"an empty required region list",
			script(top, key("a", map[string][]string{"vpcs": {"1", "", "nyc3"}}), done),
			"At least one value is required.", "vpcs: {max: 1, regions: [nyc3]}\n",
		},
		{
			"domains with neither a cap nor names",
			script(top, key("a", map[string][]string{"domains": {"", "", "", "example.com"}}), done),
			"Domains need a cap, a list of names, or both.", "domains: {names: [example.com]}\n",
		},
		{
			"an access that is not read or write",
			script(top, key("a", map[string][]string{"tags": {"admin", "write"}}), done),
			`"admin" is not one of read, write.`, "tags: {access: write}\n",
		},
		{
			"a load balancer type that does not exist",
			script(top, key("a", map[string][]string{"load_balancers": {"1", "0", "1", "nyc3", "LOCAL", "GLOBAL"}}), done),
			`"LOCAL" is not one of REGIONAL, REGIONAL_NETWORK, GLOBAL.`, "types: [GLOBAL]}\n",
		},
		{
			"no Droplet size",
			script(top, key("a", map[string][]string{"droplets": {"", "nyc3", "img", "", "", "s-1", "1", "", "", ""}}), done),
			"A value is required.", "s-1: {max: 1}\n",
		},
		{
			"a Droplet size listed twice",
			script(top, key("a", map[string][]string{"droplets": {"", "nyc3", "img", "", "s-1", "1", "", "", "s-1", ""}}), done),
			`"s-1" is already listed.`, "s-1: {max: 1}\n",
		},
		{
			"a size without regions when the section has none",
			script(top, key("a", map[string][]string{"droplets": {"", "", "", "", "s-1", "0", "1", "", "nyc3", "", "img", ""}}), done),
			"At least one value is required.", "s-1: {max: 1, regions: [nyc3], images: [img]}\n",
		},
		{
			"two volume classes of one size",
			script(top, key("a", map[string][]string{"volumes": {"", "nyc3", "50", "1", "", "50", "100", "1", "", "", ""}}), done),
			"50 GB is used by another class.", "- {max_size_gb: 100, max: 1}\n",
		},
		{
			"a volume class without regions when the section has none",
			script(top, key("a", map[string][]string{"volumes": {"", "", "50", "1", "", "nyc3", "", ""}}), done),
			"At least one value is required.", "- {max_size_gb: 50, max: 1, regions: [nyc3]}\n",
		},
		{
			"a region capped twice",
			script(top, key("a", map[string][]string{"volumes": {"", "nyc3", "50", "1", "", "", "nyc3", "0", "nyc3", ""}}), done),
			`"nyc3" already has a cap.`, "nyc3: {max_total_gb: 0}\n",
		},
		{
			"a database size without engines when the section has none",
			script(top, key("a", map[string][]string{"databases": {"", "", "nyc3", "", "db-1", "1", "", "pg", "", ""}}), done),
			"At least one value is required.", "db-1: {max: 1, engines: [pg]}\n",
		},
		{
			"no Kubernetes node size",
			script(top, key("a", map[string][]string{"kubernetes": {"1", "nyc3", "", "", "s-2", "0", "2", ""}}), done),
			"A value is required.", "s-2: {max: 2}\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			result, ui := mustRun(t, Options{}, c.answers)
			if !ui.printed(c.reason) {
				t.Errorf("reason %q not printed:\n%s", c.reason, strings.Join(ui.out, "\n"))
			}
			if !strings.Contains(string(result.YAML), c.yaml) {
				t.Errorf("YAML lacks %q:\n%s", c.yaml, result.YAML)
			}
		})
	}
}

func TestOptionalFieldsLeftEmpty(t *testing.T) {
	answers := script(top, key("a", map[string][]string{
		"droplets": {"", "nyc3", "img", "", "s-1", "1", "", "", ""},
		"volumes":  {"", "nyc3", "50", "1", "", "", ""},
	}), done)
	result, _ := mustRun(t, Options{}, answers)
	want := `    droplets:
      regions: [nyc3]
      images: [img]
      sizes:
        s-1: {max: 1}
    volumes:
      regions: [nyc3]
      classes:
        - {max_size_gb: 50, max: 1}
`
	if !strings.HasSuffix(string(result.YAML), want) {
		t.Errorf("YAML\n got:\n%s\nwant it to end with:\n%s", result.YAML, want)
	}
	if strings.Contains(string(result.YAML), "region_limits") || strings.Contains(string(result.YAML), "audit") {
		t.Errorf("fields that were not set are in the YAML:\n%s", result.YAML)
	}
}

func TestAskFailure(t *testing.T) {
	ui := &failing{}
	if _, err := Run(context.Background(), Options{UI: ui}); err == nil || err.Error() != "no terminal" {
		t.Fatalf("err %v", err)
	}
}

type failing struct{}

func (*failing) Ask(string) (string, error) { return "", errors.New("no terminal") }
func (*failing) Output(string)              {}
func (*failing) Warn(string)                {}

func TestConfirmAndChoose(t *testing.T) {
	ui := &fake{t: t, answers: []string{"", "yes", "x", "add"}}
	if ok, _ := Confirm(ui, "Write it?", false); ok {
		t.Error("an empty answer is not the default")
	}
	if ok, _ := Confirm(ui, "Write it?", false); !ok {
		t.Error("yes is not true")
	}
	if got, _ := Choose(ui, "What now", []string{"add", "cancel"}, "cancel"); got != "add" {
		t.Errorf("choice %q", got)
	}
	if ui.asked[0] != "Write it? [y/N]:" || ui.asked[2] != "What now (add or cancel) [cancel]:" {
		t.Errorf("asked %q", ui.asked)
	}
}
