package policy

import (
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/josegonzalez/digitalocean-proxy/config"
)

// base is what every key gets: the always-allowed routes and what
// DigitalOcean requires next to them.
var baseScopes = []string{
	"account:read", "actions:read", "droplet:read", "image:read", "regions:read", "sizes:read", "snapshot:read",
}

// scopesOf returns the scopes of a key with the given sections and extra
// key fields, such as "budget_monthly_usd: 40".
func scopesOf(t *testing.T, sections map[string]string, extra ...string) []string {
	t.Helper()
	sections = with(sections, nil)
	for _, line := range extra {
		name, value, _ := strings.Cut(line, ": ")
		sections[name] = value
	}
	_, key := load(t, sections)
	return Scopes(key)
}

func has(list []string, name string) bool {
	return contains(list, name)
}

// wantScopes checks that got is exactly the base scopes plus extra.
func wantScopes(t *testing.T, got []string, extra ...string) {
	t.Helper()
	want := append(append([]string{}, baseScopes...), extra...)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("scopes\n got %v\nwant %v", got, want)
	}
}

func TestEveryRouteHasKnownScopes(t *testing.T) {
	_, key := load(t, stage4)
	for _, r := range routes {
		if r.scopes == nil {
			t.Errorf("%s %s has no scopes", r.Method, r.Pattern)
			continue
		}
		names := r.scopes(key)
		if len(names) == 0 {
			t.Errorf("%s %s has no scopes for the example policy", r.Method, r.Pattern)
		}
		for _, name := range names {
			if _, ok := scopeRequires[name]; !ok {
				t.Errorf("%s %s: %q is not a known scope", r.Method, r.Pattern, name)
			}
		}
	}
}

func TestScopeRequiresIsClosed(t *testing.T) {
	for name, required := range scopeRequires {
		for _, r := range required {
			if _, ok := scopeRequires[r]; !ok {
				t.Errorf("%s requires %q, which is not a known scope", name, r)
			}
			if r == name {
				t.Errorf("%s requires itself", name)
			}
		}
	}
}

func TestLookupPathsResolve(t *testing.T) {
	paths := []string{"/v2/droplets", "/v2/volumes", "/v2/sizes", "/v2/databases", "/v2/kubernetes/clusters"}
	for _, path := range CountPaths {
		path, _, _ = strings.Cut(path, "?")
		paths = append(paths, path)
	}
	for _, path := range paths {
		if r, _ := Match("GET", path); r == nil {
			t.Errorf("lookup path %s matches no route", path)
		}
	}
	_, key := load(t, with(stage4, map[string]string{"budget_monthly_usd": "40"}))
	for _, path := range lookupPaths(key) {
		if r, _ := Match("GET", path); r == nil {
			t.Errorf("lookup path %s of the example key matches no route", path)
		}
	}
}

func TestAlwaysAllowedScopes(t *testing.T) {
	want := map[string][]string{
		"/v2/account":   {"account:read"},
		"/v2/sizes":     {"sizes:read", "regions:read"},
		"/v2/regions":   {"regions:read"},
		"/v2/images":    {"image:read"},
		"/v2/actions/1": {"actions:read"},
	}
	for path, scopes := range want {
		r, _ := Match("GET", path)
		if r == nil {
			t.Fatalf("no route for %s", path)
		}
		if got := r.scopes(&config.Key{}); !reflect.DeepEqual(got, scopes) {
			t.Errorf("%s: got %v, want %v", path, got, scopes)
		}
	}
	wantScopes(t, scopesOf(t, map[string]string{"firewalls": "{max: 1}"}),
		"firewall:read", "firewall:create", "firewall:update", "firewall:delete")
}

func TestScopesPerSection(t *testing.T) {
	droplets := "{regions: [nyc3], images: [ubuntu-24-04-x64], sizes: {s-1vcpu-1gb: {max: 1}}}"
	volumeScopes := []string{
		"block_storage:read", "block_storage:create", "block_storage:update", "block_storage:delete",
		"block_storage_action:read", "block_storage_action:create",
	}
	cases := []struct {
		name     string
		sections map[string]string
		want     []string
	}{
		{"droplets", map[string]string{"droplets": droplets},
			[]string{"droplet:create", "droplet:update", "droplet:delete", "droplet:admin", "vpc:read"}},
		{"droplets with backups need nothing more", map[string]string{"droplets": strings.Replace(droplets, "{regions", "{backups: true, regions", 1)},
			[]string{"droplet:create", "droplet:update", "droplet:delete", "droplet:admin", "vpc:read"}},
		{"volumes", map[string]string{"volumes": "{regions: [nyc3], classes: [{max_size_gb: 50, max: 1}]}"}, volumeScopes},
		{"vpcs", map[string]string{"vpcs": "{max: 1, regions: [nyc3]}"},
			[]string{"vpc:read", "vpc:create", "vpc:update", "vpc:delete"}},
		{"domains", map[string]string{"domains": "{max: 1}"},
			[]string{"domain:read", "domain:create", "domain:update", "domain:delete"}},
		{"reserved IPs", map[string]string{"reserved_ips": "{max: 1, regions: [nyc3]}"},
			[]string{"reserved_ip:read", "reserved_ip:create", "reserved_ip:update", "reserved_ip:delete", "project:read"}},
		{"ssh keys, read", map[string]string{"ssh_keys": "{access: read}"}, []string{"ssh_key:read"}},
		{"ssh keys, write", map[string]string{"ssh_keys": "{access: write}"},
			[]string{"ssh_key:read", "ssh_key:create", "ssh_key:update", "ssh_key:delete"}},
		{"tags, read", map[string]string{"tags": "{access: read}"}, []string{"tag:read"}},
		{"tags, write", map[string]string{"tags": "{access: write}"}, []string{"tag:read", "tag:create", "tag:delete"}},
		{"load balancers", map[string]string{"load_balancers": "{max: 1, max_size_unit: 1, regions: [nyc3], types: [REGIONAL]}"},
			[]string{"load_balancer:read", "load_balancer:create", "load_balancer:update", "load_balancer:delete",
				"certificate:read", "tag:read", "vpc:read"}},
		{"projects", map[string]string{"projects": "{max: 2}"},
			[]string{"project:read", "project:create", "project:update", "project:delete", "project:assign_resource"}},
		{"snapshots without droplets", map[string]string{"snapshots": "{max_droplet: 1, max_volume: 1}"},
			[]string{"snapshot:delete", "image:delete", "block_storage:read", "block_storage_snapshot:read", "block_storage_snapshot:create"}},
		{"snapshots with droplets add image:create", map[string]string{"snapshots": "{max_droplet: 1, max_volume: 1}", "droplets": droplets},
			[]string{"droplet:create", "droplet:update", "droplet:delete", "droplet:admin", "vpc:read", "image:create",
				"snapshot:delete", "image:delete", "block_storage:read", "block_storage_snapshot:read", "block_storage_snapshot:create"}},
		{"databases", map[string]string{"databases": "{engines: [pg], regions: [nyc3], sizes: {db-s-1vcpu-1gb: {max: 1}}}"},
			[]string{"database:read", "database:create", "database:update", "database:delete"}},
		{"kubernetes", map[string]string{"kubernetes": "{max: 1, regions: [nyc3], node_sizes: {s-2vcpu-4gb: {max: 1}}}"},
			[]string{"kubernetes:read", "kubernetes:create", "kubernetes:update", "kubernetes:delete", "kubernetes:access_cluster"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantScopes(t, scopesOf(t, c.sections), c.want...)
		})
	}
}

func TestScopesOfCappedCreates(t *testing.T) {
	droplets := "{max: 0, regions: [nyc3], images: [ubuntu-24-04-x64], sizes: {s-1vcpu-1gb: {max: 1}}}"
	cases := []struct {
		name     string
		sections map[string]string
		absent   []string
		present  []string
	}{
		{"firewalls", map[string]string{"firewalls": "{max: 0}"},
			[]string{"firewall:create"}, []string{"firewall:read", "firewall:update", "firewall:delete"}},
		{"vpcs", map[string]string{"vpcs": "{max: 0, regions: [nyc3]}"},
			[]string{"vpc:create"}, []string{"vpc:read", "vpc:update", "vpc:delete"}},
		// Records are created with domain:create too, so it stays.
		{"domains", map[string]string{"domains": "{max: 0}"},
			nil, []string{"domain:read", "domain:create", "domain:update", "domain:delete"}},
		{"reserved IPs", map[string]string{"reserved_ips": "{max: 0, regions: [nyc3]}"},
			[]string{"reserved_ip:create"}, []string{"reserved_ip:read", "reserved_ip:update", "reserved_ip:delete"}},
		{"load balancers", map[string]string{"load_balancers": "{max: 0, max_size_unit: 1, regions: [nyc3], types: [REGIONAL]}"},
			[]string{"load_balancer:create"}, []string{"load_balancer:read", "load_balancer:update", "load_balancer:delete"}},
		{"projects", map[string]string{"projects": "{max: 0}"},
			[]string{"project:create"}, []string{"project:read", "project:update", "project:delete", "project:assign_resource"}},
		// A resize needs droplet:create too, so it stays.
		{"droplets", map[string]string{"droplets": droplets},
			nil, []string{"droplet:read", "droplet:create", "droplet:update", "droplet:delete"}},
		{"volumes", map[string]string{"volumes": "{max: 0, regions: [nyc3], classes: [{max_size_gb: 50, max: 1}]}"},
			[]string{"block_storage:create"}, []string{"block_storage:read", "block_storage:delete", "block_storage_action:create"}},
		// Databases, users, pools and topics are created with database:create too.
		{"databases", map[string]string{"databases": "{max: 0, engines: [pg], regions: [nyc3], sizes: {db-s-1vcpu-1gb: {max: 1}}}"},
			nil, []string{"database:read", "database:create", "database:update", "database:delete"}},
		// Node pools are created with kubernetes:update.
		{"kubernetes", map[string]string{"kubernetes": "{max: 0, regions: [nyc3], node_sizes: {s-2vcpu-4gb: {max: 1}}}"},
			[]string{"kubernetes:create"}, []string{"kubernetes:read", "kubernetes:update", "kubernetes:delete"}},
		{"volume snapshots", map[string]string{"snapshots": "{max_droplet: 1, max_volume: 0}"},
			[]string{"block_storage_snapshot:create"}, []string{"block_storage_snapshot:read", "snapshot:delete"}},
		{"droplet snapshots", map[string]string{"snapshots": "{max_droplet: 0, max_volume: 1}", "droplets": strings.Replace(droplets, "max: 0, ", "", 1)},
			[]string{"image:create"}, []string{"droplet:update", "snapshot:delete", "block_storage_snapshot:create"}},
		{"no snapshots section", map[string]string{"droplets": strings.Replace(droplets, "max: 0, ", "", 1)},
			[]string{"image:create"}, []string{"droplet:update"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := scopesOf(t, c.sections)
			for _, name := range c.absent {
				if has(got, name) {
					t.Errorf("%s should be absent: %v", name, got)
				}
			}
			for _, name := range c.present {
				if !has(got, name) {
					t.Errorf("%s should be present: %v", name, got)
				}
			}
		})
	}
}

func TestScopesOfVolumesCappedByRegion(t *testing.T) {
	capped := "{regions: [nyc3, sfo3], classes: [{max_size_gb: 50, max: 1}], region_limits: {nyc3: {max_total_gb: 0}, sfo3: {max_total_gb: 0}}}"
	got := scopesOf(t, map[string]string{"volumes": capped})
	if has(got, "block_storage:create") {
		t.Errorf("block_storage:create should be absent: %v", got)
	}
	for _, name := range []string{"block_storage:read", "block_storage:delete", "block_storage_action:read", "block_storage_action:create"} {
		if !has(got, name) {
			t.Errorf("%s should be present: %v", name, got)
		}
	}
	open := strings.Replace(capped, ", sfo3: {max_total_gb: 0}", "", 1)
	if got := scopesOf(t, map[string]string{"volumes": open}); !has(got, "block_storage:create") {
		t.Errorf("block_storage:create should be present with sfo3 uncapped: %v", got)
	}
}

func TestScopesOfBudgetLookups(t *testing.T) {
	budget := "budget_monthly_usd: 40"
	t.Run("volumes only still lists Droplets", func(t *testing.T) {
		got := scopesOf(t, map[string]string{"volumes": "{regions: [nyc3], classes: [{max_size_gb: 50, max: 1}]}"}, budget)
		if !has(got, "droplet:read") || !has(got, "sizes:read") {
			t.Errorf("got %v", got)
		}
	})
	t.Run("kubernetes only lists Droplets and volumes", func(t *testing.T) {
		kubernetes := map[string]string{"kubernetes": "{max: 1, regions: [nyc3], node_sizes: {s-2vcpu-4gb: {max: 1}}}"}
		if got := scopesOf(t, kubernetes); has(got, "block_storage:read") {
			t.Errorf("block_storage:read without a budget: %v", got)
		}
		got := scopesOf(t, kubernetes, budget)
		if !has(got, "droplet:read") || !has(got, "block_storage:read") {
			t.Errorf("got %v", got)
		}
	})
	t.Run("firewalls only looks nothing up", func(t *testing.T) {
		wantScopes(t, scopesOf(t, map[string]string{"firewalls": "{max: 1}"}, budget),
			"firewall:read", "firewall:create", "firewall:update", "firewall:delete")
	})
}

func TestScopesOfExampleConfig(t *testing.T) {
	data, err := os.ReadFile("../digitalocean-proxy.example.yml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"account:read", "actions:read",
		"block_storage:create", "block_storage:delete", "block_storage:read", "block_storage:update",
		"block_storage_action:create", "block_storage_action:read",
		"block_storage_snapshot:create", "block_storage_snapshot:read",
		"certificate:read",
		"database:create", "database:delete", "database:read", "database:update",
		"domain:create", "domain:delete", "domain:read", "domain:update",
		"droplet:admin", "droplet:create", "droplet:delete", "droplet:read", "droplet:update",
		"firewall:create", "firewall:delete", "firewall:read", "firewall:update",
		"image:create", "image:delete", "image:read",
		"kubernetes:access_cluster", "kubernetes:create", "kubernetes:delete", "kubernetes:read", "kubernetes:update",
		"load_balancer:create", "load_balancer:delete", "load_balancer:read", "load_balancer:update",
		"project:assign_resource", "project:create", "project:delete", "project:read", "project:update",
		"regions:read",
		"reserved_ip:create", "reserved_ip:delete", "reserved_ip:read", "reserved_ip:update",
		"sizes:read",
		"snapshot:delete", "snapshot:read",
		"ssh_key:read",
		"tag:create", "tag:delete", "tag:read",
		"vpc:create", "vpc:delete", "vpc:read", "vpc:update",
	}
	if got := Scopes(cfg.Keys[0]); !reflect.DeepEqual(got, want) {
		t.Errorf("scopes\n got %v\nwant %v", got, want)
	}
}
