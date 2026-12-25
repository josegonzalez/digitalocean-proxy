package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var env = map[string]string{"K1": "key-1", "T1": "token-1", "K2": "key-2", "T2": "token-2", "T1B": "token-1", "K1B": "key-1", "EMPTY": ""}

func getenv(name string) string { return env[name] }

// one builds a config with a single key holding the given lines.
func one(lines ...string) string {
	return "keys:\n  - name: a\n    key_env: K1\n    token_env: T1\n" + indent(lines)
}

func indent(lines []string) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString("    " + l + "\n")
	}
	return b.String()
}

func TestLoadErrors(t *testing.T) {
	cases := map[string]string{
		"missing env var":            "keys:\n  - {name: a, key_env: NOPE, token_env: T1}\n",
		"empty env var":              "keys:\n  - {name: a, key_env: K1, token_env: EMPTY}\n",
		"duplicate key value":        "keys:\n  - {name: a, key_env: K1, token_env: T1}\n  - {name: b, key_env: K1B, token_env: T2}\n",
		"duplicate name":             "keys:\n  - {name: a, key_env: K1, token_env: T1}\n  - {name: a, key_env: K2, token_env: T2}\n",
		"same token":                 "keys:\n  - {name: a, key_env: K1, token_env: T1}\n  - {name: b, key_env: K2, token_env: T1B}\n",
		"no keys":                    "upstream: https://example.com\n",
		"unknown field":              one("firewall: {max: 1}"),
		"pending timeout zero":       "pending_timeout: 0s\n" + one(),
		"pending timeout bad":        "pending_timeout: soon\n" + one(),
		"volume price zero":          "volume_price_per_gb_usd: 0\n" + one(),
		"budget zero":                one("budget_monthly_usd: 0"),
		"droplets no sizes":          one("droplets: {regions: [nyc3], images: [i]}"),
		"droplets empty sizes":       one("droplets: {regions: [nyc3], images: [i], sizes: {}}"),
		"size without max":           one("droplets: {regions: [nyc3], images: [i], sizes: {s: {}}}"),
		"size max zero":              one("droplets: {regions: [nyc3], images: [i], sizes: {s: {max: 0}}}"),
		"size no regions anywhere":   one("droplets: {images: [i], sizes: {s: {max: 1}}}"),
		"size no images anywhere":    one("droplets: {regions: [nyc3], sizes: {s: {max: 1}}}"),
		"size empty regions":         one("droplets: {regions: [nyc3], images: [i], sizes: {s: {max: 1, regions: []}}}"),
		"droplets negative max":      one("droplets: {max: -1, regions: [nyc3], images: [i], sizes: {s: {max: 1}}}"),
		"volumes no classes":         one("volumes: {regions: [nyc3]}"),
		"volumes empty classes":      one("volumes: {regions: [nyc3], classes: []}"),
		"class without max":          one("volumes: {regions: [nyc3], classes: [{max_size_gb: 50}]}"),
		"class without max_size_gb":  one("volumes: {regions: [nyc3], classes: [{max: 1}]}"),
		"duplicate class size":       one("volumes: {regions: [nyc3], classes: [{max_size_gb: 50, max: 1}, {max_size_gb: 50, max: 2}]}"),
		"class no regions anywhere":  one("volumes: {classes: [{max_size_gb: 50, max: 1}]}"),
		"empty region limits":        one("volumes: {regions: [nyc3], classes: [{max_size_gb: 50, max: 1}], region_limits: {}}"),
		"firewalls without max":      one("firewalls: {}"),
		"vpcs without max":           one("vpcs: {regions: [nyc3]}"),
		"vpcs without regions":       one("vpcs: {max: 1}"),
		"reserved ips without max":   one("reserved_ips: {regions: [nyc3]}"),
		"reserved ips no regions":    one("reserved_ips: {max: 1}"),
		"negative max":               one("firewalls: {max: -1}"),
		"domains empty":              one("domains: {}"),
		"invalid access":             one("ssh_keys: {access: admin}"),
		"lb missing max":             one("load_balancers: {max_size_unit: 2, regions: [nyc3], types: [REGIONAL]}"),
		"lb missing size unit":       one("load_balancers: {max: 1, regions: [nyc3], types: [REGIONAL]}"),
		"lb missing regions":         one("load_balancers: {max: 1, max_size_unit: 2, types: [REGIONAL]}"),
		"lb missing types":           one("load_balancers: {max: 1, max_size_unit: 2, regions: [nyc3]}"),
		"lb bogus type":              one("load_balancers: {max: 1, max_size_unit: 2, regions: [nyc3], types: [BOGUS]}"),
		"projects without max":       one("projects: {}"),
		"snapshots missing droplet":  one("snapshots: {max_volume: 1}"),
		"snapshots missing volume":   one("snapshots: {max_droplet: 1}"),
		"databases no sizes":         one("databases: {engines: [pg], regions: [nyc3]}"),
		"databases empty sizes":      one("databases: {engines: [pg], regions: [nyc3], sizes: {}}"),
		"database size no engines":   one("databases: {regions: [nyc3], sizes: {s: {max: 1}}}"),
		"database size no regions":   one("databases: {engines: [pg], sizes: {s: {max: 1}}}"),
		"kubernetes missing max":     one("kubernetes: {regions: [nyc3], node_sizes: {s: {max: 1}}}"),
		"kubernetes missing regions": one("kubernetes: {max: 1, node_sizes: {s: {max: 1}}}"),
		"kubernetes no node sizes":   one("kubernetes: {max: 1, regions: [nyc3]}"),
		"node size without max":      one("kubernetes: {max: 1, regions: [nyc3], node_sizes: {s: {}}}"),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load([]byte(data), getenv); err == nil {
				t.Fatalf("config loaded, want an error:\n%s", data)
			}
		})
	}
}

func TestLoads(t *testing.T) {
	cfg, err := Load([]byte(one(
		"firewalls: {max: 0}",
		"droplets: {regions: [nyc3], images: [i], sizes: {a: {max: 2}, b: {max: 1, regions: [sfo3], images: [j]}}}",
		"volumes: {regions: [nyc3], classes: [{max_size_gb: 100, max: 1, regions: [sfo3]}, {max_size_gb: 50, max: 2}]}",
		"domains: {names: [agents.example.com]}",
		"databases: {engines: [pg], regions: [nyc3], sizes: {d: {max: 2}}}",
		"kubernetes: {max: 1, regions: [nyc3], node_sizes: {n: {max: 3}}}",
	)), getenv)
	if err != nil {
		t.Fatal(err)
	}
	k := cfg.Keys[0]
	if k.KeyValue != "key-1" || k.Token != "token-1" {
		t.Errorf("key %q token %q", k.KeyValue, k.Token)
	}
	if cfg.Upstream != DefaultUpstream || cfg.UpstreamURL.Host != "api.digitalocean.com" {
		t.Errorf("upstream %q", cfg.Upstream)
	}
	if cfg.VolumePrice != 0.10 || cfg.PendingTimeout != time.Hour {
		t.Errorf("price %v timeout %v", cfg.VolumePrice, cfg.PendingTimeout)
	}
	if *k.Firewalls.Max != 0 {
		t.Errorf("firewalls.max %d", *k.Firewalls.Max)
	}
	d := k.Droplets
	if d.Max != nil || d.Backups {
		t.Errorf("droplets max %v backups %v", d.Max, d.Backups)
	}
	if got := d.Sizes["a"]; got.Regions[0] != "nyc3" || got.Images[0] != "i" {
		t.Errorf("size a did not inherit: %+v", got)
	}
	if got := d.Sizes["b"]; got.Regions[0] != "sfo3" || got.Images[0] != "j" {
		t.Errorf("size b lost its own lists: %+v", got)
	}
	v := k.Volumes
	if v.Max != nil || v.RegionLimits != nil {
		t.Errorf("volumes max %v limits %v", v.Max, v.RegionLimits)
	}
	if *v.Classes[0].MaxSizeGB != 50 || v.Classes[0].Regions[0] != "nyc3" || v.Classes[1].Regions[0] != "sfo3" {
		t.Errorf("classes not sorted or inherited: %+v %+v", v.Classes[0], v.Classes[1])
	}
	if k.Domains.Max != nil {
		t.Errorf("domains.max %v", k.Domains.Max)
	}
	if k.Databases.Max != nil || k.Databases.MaxStorageMiB != nil || k.Databases.Sizes["d"].Engines[0] != "pg" {
		t.Errorf("databases %+v", k.Databases)
	}
	if k.Kubernetes.HA {
		t.Error("kubernetes.ha defaulted to true")
	}
}

func TestOptionalTopLevel(t *testing.T) {
	cfg, err := Load([]byte("upstream: http://127.0.0.1:9\nvolume_price_per_gb_usd: 0.2\npending_timeout: 50ms\n"+one("audit: true", "budget_monthly_usd: 40")), getenv)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.VolumePrice != 0.2 || cfg.PendingTimeout != 50*time.Millisecond || !cfg.Keys[0].Audit || *cfg.Keys[0].BudgetMonthlyUSD != 40 {
		t.Errorf("%+v", cfg)
	}
}

func TestExampleConfigLoads(t *testing.T) {
	data, err := os.ReadFile("../digitalocean-proxy.example.yml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(data, func(name string) string { return "value-of-" + name })
	if err != nil {
		t.Fatal(err)
	}
	if k := cfg.Keys[0]; k.Kubernetes == nil || k.Databases == nil || *k.BudgetMonthlyUSD != 40 {
		t.Errorf("example key %+v", k)
	}
}

// TestDocExamplesLoad loads every YAML block in the docs that is a config.
func TestDocExamplesLoad(t *testing.T) {
	files, err := filepath.Glob("../docs/*.md")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, "../README.md")
	loaded := 0
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.Split(string(data), "```")
		for i := 1; i < len(parts); i += 2 {
			block, ok := strings.CutPrefix(parts[i], "yaml\n")
			if !ok || !strings.Contains("\n"+block, "\nkeys:\n") {
				continue
			}
			if _, err := Load([]byte(block), func(name string) string { return "value-of-" + name }); err != nil {
				t.Errorf("%s, block %d: %v", file, i/2+1, err)
			}
			loaded++
		}
	}
	if loaded < 15 {
		t.Errorf("only %d config examples found", loaded)
	}
}

// paths returns the problem paths of err, which must be a Problems.
func paths(t *testing.T, err error) []string {
	t.Helper()
	var problems Problems
	if !errors.As(err, &problems) {
		t.Fatalf("error is %T, want Problems: %v", err, err)
	}
	out := make([]string, len(problems))
	for i, p := range problems {
		out[i] = p.Path
	}
	return out
}

func TestParseNeedsNoEnv(t *testing.T) {
	cfg, err := Parse([]byte("keys:\n  - {name: a, key_env: NOPE, token_env: NOPE_TOO, firewalls: {max: 1}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if k := cfg.Keys[0]; k.KeyValue != "" || k.Token != "" {
		t.Errorf("Parse read the environment: %+v", k)
	}
	if cfg.UpstreamURL == nil || cfg.PendingTimeout != time.Hour {
		t.Errorf("defaults not applied: %+v", cfg)
	}
}

func TestParseReportsEverySchemaProblem(t *testing.T) {
	_, err := Parse([]byte(one(
		"firewall: {max: 1}",
		"firewalls: {}",
		"projects: {max: -1}",
		"domains: {}",
		"ssh_keys: {access: admin}",
		"droplets: {regions: [nyc3], images: [123, true], sizes: {s: {max: 0}}}",
		"volumes: {regions: [nyc3], classes: [{max: 1}]}",
		"audit: \"yes\"",
	)))
	want := []string{
		"keys[0].audit",
		"keys[0].domains",
		"keys[0].droplets.images[1]",
		"keys[0].droplets.sizes.s.max",
		"keys[0].firewall",
		"keys[0].firewalls.max",
		"keys[0].projects.max",
		"keys[0].ssh_keys.access",
		"keys[0].volumes.classes[0].max_size_gb",
	}
	if got := paths(t, err); !slices.Equal(got, want) {
		t.Errorf("paths\n got %v\nwant %v", got, want)
	}
	for _, want := range []string{
		"keys[0].firewall: unknown field",
		"keys[0].firewalls.max: is required",
		"keys[0].projects.max: must be at least 0",
		"keys[0].domains: must not be empty",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
}

func TestParseReportsEveryRuleProblem(t *testing.T) {
	data := "upstream: nope\npending_timeout: soon\nkeys:\n" +
		"  - name: a\n    key_env: K1\n    token_env: T1\n" +
		"    droplets: {sizes: {s: {max: 1}}}\n" +
		"    databases: {sizes: {d: {max: 1}}}\n" +
		"  - name: a\n    key_env: K2\n    token_env: T2\n" +
		"    volumes: {classes: [{max_size_gb: 50, max: 1}, {max_size_gb: 50, max: 2, regions: [nyc3]}]}\n"
	_, err := Parse([]byte(data))
	want := []string{
		"keys[0].databases.sizes.d.engines",
		"keys[0].databases.sizes.d.regions",
		"keys[0].droplets.sizes.s.images",
		"keys[0].droplets.sizes.s.regions",
		"keys[1].name",
		"keys[1].volumes.classes[0].regions",
		"keys[1].volumes.classes[1].max_size_gb",
		"pending_timeout",
		"upstream",
	}
	if got := paths(t, err); !slices.Equal(got, want) {
		t.Errorf("paths\n got %v\nwant %v", got, want)
	}
}

func TestParseOddDocuments(t *testing.T) {
	cases := map[string]string{
		"empty":           "",
		"not a mapping":   "- a\n- b\n",
		"invalid YAML":    "keys: [",
		"null section":    one("firewalls:"),
		"null key":        "keys:\n  -\n",
		"number as name":  "keys:\n  - {name: 1, key_env: K1, token_env: T1}\n",
		"non-string keys": "1: 2\n",
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(data))
			if len(paths(t, err)) == 0 {
				t.Fatal("no problems reported")
			}
		})
	}
}

func TestNumericImageLoads(t *testing.T) {
	cfg, err := Parse([]byte(one("droplets: {regions: [nyc3], images: [12345, ubuntu-24-04-x64], sizes: {s: {max: 1}}}")))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Keys[0].Droplets.Sizes["s"].Images; !slices.Equal(got, []string{"12345", "ubuntu-24-04-x64"}) {
		t.Errorf("images %v", got)
	}
}

func TestResolveEnv(t *testing.T) {
	two := func(key1, token1, key2, token2 string) *Config {
		t.Helper()
		cfg, err := Parse([]byte(fmt.Sprintf("keys:\n  - {name: a, key_env: %s, token_env: %s}\n  - {name: b, key_env: %s, token_env: %s}\n", key1, token1, key2, token2)))
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	t.Run("resolves", func(t *testing.T) {
		cfg := two("K1", "T1", "K2", "T2")
		if err := cfg.ResolveEnv(getenv); err != nil {
			t.Fatal(err)
		}
		if cfg.Keys[1].KeyValue != "key-2" || cfg.Keys[1].Token != "token-2" {
			t.Errorf("key %+v", cfg.Keys[1])
		}
	})
	t.Run("every missing variable", func(t *testing.T) {
		err := two("NOPE", "EMPTY", "K2", "NOPE").ResolveEnv(getenv)
		want := []string{"keys[0].key_env", "keys[0].token_env", "keys[1].token_env"}
		if got := paths(t, err); !slices.Equal(got, want) {
			t.Errorf("paths %v, want %v", got, want)
		}
	})
	t.Run("shared values", func(t *testing.T) {
		err := two("K1", "T1", "K1B", "T1B").ResolveEnv(getenv)
		want := []string{"keys[1].key_env", "keys[1].token_env"}
		if got := paths(t, err); !slices.Equal(got, want) {
			t.Errorf("paths %v, want %v", got, want)
		}
	})
}

func TestProblemsError(t *testing.T) {
	err := Problems{{Path: "keys[0].name", Message: "is required"}, {Message: "parsing config: bad"}}
	if got, want := err.Error(), "keys[0].name: is required\nparsing config: bad"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
