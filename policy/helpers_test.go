package policy

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/josegonzalez/digitalocean-proxy/config"
)

// stage1 is the config example's stage 1 sections, without a budget.
var stage1 = map[string]string{
	"droplets":     "{max: 3, regions: [nyc3], images: [ubuntu-24-04-x64], backups: false, sizes: {s-1vcpu-1gb: {max: 2}, s-1vcpu-2gb: {max: 1, regions: [nyc3], images: [ubuntu-24-04-x64]}}}",
	"volumes":      "{max: 3, regions: [nyc3], classes: [{max_size_gb: 50, max: 2}, {max_size_gb: 100, max: 1, regions: [nyc3]}], region_limits: {nyc3: {max_total_gb: 150}}}",
	"firewalls":    "{max: 2}",
	"vpcs":         "{max: 2, regions: [nyc3]}",
	"domains":      "{max: 1, names: [agents.example.com]}",
	"reserved_ips": "{max: 1, regions: [nyc3]}",
	"ssh_keys":     "{access: read}",
	"tags":         "{access: write}",
}

var stage2 = with(stage1, map[string]string{
	"load_balancers": "{max: 1, max_size_unit: 2, regions: [nyc3], types: [REGIONAL]}",
	"projects":       "{max: 2}",
	"snapshots":      "{max_droplet: 2, max_volume: 2}",
})

var stage3 = with(stage2, map[string]string{
	"databases": "{max: 1, engines: [pg], regions: [nyc3], max_storage_mib: 61440, sizes: {db-s-1vcpu-1gb: {max: 2}}}",
})

var stage4 = with(stage3, map[string]string{
	"kubernetes": "{max: 1, regions: [nyc3], ha: false, node_sizes: {s-2vcpu-4gb: {max: 3}}}",
})

// with returns base with over applied. A value of "-" removes a section.
func with(base, over map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		if v == "-" {
			delete(out, k)
			continue
		}
		out[k] = v
	}
	return out
}

// load builds a config with one key holding the given sections.
func load(t *testing.T, sections map[string]string) (*config.Config, *config.Key) {
	t.Helper()
	names := make([]string, 0, len(sections))
	for name := range sections {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("keys:\n  - name: agent-1\n    key_env: K\n    token_env: T\n")
	for _, name := range names {
		fmt.Fprintf(&b, "    %s: %s\n", name, sections[name])
	}
	cfg, err := config.Load([]byte(b.String()), func(name string) string { return "value-of-" + name })
	if err != nil {
		t.Fatalf("config: %v\n%s", err, b.String())
	}
	return cfg, cfg.Keys[0]
}

type tc struct {
	name   string
	base   map[string]string
	over   map[string]string
	method string
	path   string
	body   string
	ctype  string
	st     *State
	want   int // 0 means allowed
	reason string
}

func run(t *testing.T, defaults map[string]string, cases []tc) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			base := defaults
			if c.base != nil {
				base = c.base
			}
			cfg, key := load(t, with(base, c.over))
			ctype := c.ctype
			if ctype == "" {
				ctype = "application/json"
			}
			got, reason := decide(cfg, key, c.method, c.path, ctype, c.body, c.st)
			if got != c.want {
				t.Fatalf("%s %s %s: got %d (%s), want %d", c.method, c.path, c.body, got, reason, c.want)
			}
			if c.reason != "" && !strings.Contains(reason, c.reason) {
				t.Fatalf("reason %q does not contain %q", reason, c.reason)
			}
		})
	}
}

// decide runs the static and lookup checks and returns 0 when allowed.
func decide(cfg *config.Config, key *config.Key, method, path, ctype, body string, st *State) (int, string) {
	req, rej := Prepare(cfg, key, method, path, ctype, []byte(body))
	if rej != nil {
		return rej.Status, rej.Reason
	}
	if !req.Needs().Any() {
		return 0, ""
	}
	if st == nil {
		st = &State{}
	}
	if st.Counts == nil {
		st.Counts = map[string]int{}
	}
	if rej := req.Decide(st); rej != nil {
		return rej.Status, rej.Reason
	}
	return 0, ""
}

// obj builds a JSON object from a base and key, value overrides. A nil value
// removes the key.
func obj(base map[string]any, kv ...any) string {
	m := map[string]any{}
	for k, v := range base {
		m[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == nil {
			delete(m, kv[i].(string))
			continue
		}
		m[kv[i].(string)] = kv[i+1]
	}
	out, _ := json.Marshal(m)
	return string(out)
}

// dr builds Droplets in nyc3 with IDs 1, 2, ... and the given sizes.
func dr(sizes ...string) []Droplet {
	var out []Droplet
	for i, s := range sizes {
		out = append(out, Droplet{ID: strconv.Itoa(i + 1), Sizes: []string{s}, Region: "nyc3"})
	}
	return out
}

// vid is the ID of the n-th test volume.
func vid(n int) string {
	return fmt.Sprintf("00000000-0000-0000-0000-%012d", n)
}

// vols builds volumes in nyc3 with the given sizes.
func vols(gbs ...int) []Volume {
	var out []Volume
	for i, gb := range gbs {
		out = append(out, Volume{ID: vid(i + 1), GBs: []int{gb}, Region: "nyc3"})
	}
	return out
}

func counts(name string, n int) *State {
	return &State{Counts: map[string]int{name: n}}
}

const (
	small = "s-1vcpu-1gb"
	large = "s-1vcpu-2gb"
	huge  = "s-8vcpu-16gb"
	uuid1 = "11111111-1111-1111-1111-111111111111"
)
