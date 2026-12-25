package policy

import (
	"sort"
	"strings"

	"github.com/josegonzalez/digitalocean-proxy/config"
)

// The scope of each route is the one DigitalOcean's API reference names for
// the endpoint. scopeRequires is the "Required Scopes" list of each scope's
// page under https://docs.digitalocean.com/reference/api/scopes/: the scopes
// DigitalOcean wants on a token next to it.
var scopeRequires = map[string][]string{
	"account:read": nil,
	"actions:read": nil,
	"regions:read": nil,
	"sizes:read":   {"regions:read"},

	"droplet:read":   {"regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read"},
	"droplet:create": {"droplet:read", "regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read", "vpc:read"},
	"droplet:update": {"droplet:read", "regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read"},
	"droplet:delete": {"droplet:read", "regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read"},
	"droplet:admin":  {"droplet:read", "regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read"},

	"image:read":   {"droplet:read", "regions:read", "sizes:read", "actions:read", "snapshot:read"},
	"image:create": {"image:read", "droplet:read", "regions:read", "sizes:read", "actions:read", "snapshot:read"},
	"image:delete": {"image:read", "droplet:read", "regions:read", "sizes:read", "actions:read", "snapshot:read", "snapshot:delete"},

	"snapshot:read":   {"image:read", "droplet:read", "regions:read", "sizes:read", "actions:read"},
	"snapshot:delete": {"image:delete", "image:read", "droplet:read", "regions:read", "sizes:read", "actions:read", "snapshot:read"},

	"block_storage:read":   {"droplet:read", "regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read"},
	"block_storage:create": {"block_storage:read", "droplet:read", "regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read"},
	"block_storage:update": {"block_storage:read", "droplet:read", "regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read"},
	"block_storage:delete": {"block_storage:read", "droplet:read", "regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read", "block_storage:update"},

	"block_storage_action:read":   {"block_storage:read", "droplet:read", "regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read"},
	"block_storage_action:create": {"block_storage_action:read", "block_storage:read", "droplet:read", "regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read"},

	"block_storage_snapshot:read":   {"block_storage:read", "droplet:read", "regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read"},
	"block_storage_snapshot:create": {"block_storage_snapshot:read", "block_storage:read", "droplet:read", "regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read"},

	"firewall:read":   nil,
	"firewall:create": {"firewall:read"},
	"firewall:update": {"firewall:read"},
	"firewall:delete": {"firewall:read"},

	"vpc:read":   {"regions:read", "sizes:read", "actions:read"},
	"vpc:create": {"vpc:read", "regions:read", "sizes:read", "actions:read"},
	"vpc:update": {"vpc:read", "regions:read", "sizes:read", "actions:read"},
	"vpc:delete": {"vpc:read", "regions:read", "sizes:read", "actions:read"},

	"domain:read":   nil,
	"domain:create": {"domain:read"},
	"domain:update": {"domain:read"},
	"domain:delete": {"domain:read"},

	"reserved_ip:read":   {"droplet:read", "regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read"},
	"reserved_ip:create": {"reserved_ip:read", "droplet:read", "regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read", "project:read"},
	"reserved_ip:update": {"reserved_ip:read", "droplet:read", "regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read"},
	"reserved_ip:delete": {"reserved_ip:read", "droplet:read", "regions:read", "sizes:read", "actions:read", "image:read", "snapshot:read"},

	"ssh_key:read":   nil,
	"ssh_key:create": {"ssh_key:read"},
	"ssh_key:update": {"ssh_key:read"},
	"ssh_key:delete": {"ssh_key:read"},

	"tag:read":   nil,
	"tag:create": {"tag:read"},
	"tag:delete": {"tag:read"},

	"load_balancer:read":   {"regions:read", "sizes:read", "actions:read", "droplet:read", "image:read", "snapshot:read", "tag:read", "vpc:read"},
	"load_balancer:create": {"load_balancer:read", "regions:read", "sizes:read", "actions:read", "droplet:read", "image:read", "snapshot:read", "tag:read", "vpc:read"},
	"load_balancer:update": {"load_balancer:read", "regions:read", "sizes:read", "actions:read", "droplet:read", "image:read", "snapshot:read", "tag:read", "vpc:read"},
	"load_balancer:delete": {"load_balancer:read", "regions:read", "sizes:read", "actions:read", "droplet:read", "image:read", "snapshot:read", "tag:read", "vpc:read"},

	"certificate:read": nil,

	"project:read":            nil,
	"project:create":          {"project:read"},
	"project:update":          {"project:read"},
	"project:delete":          {"project:read"},
	"project:assign_resource": {"project:read"},

	"database:read":   {"regions:read", "sizes:read", "actions:read"},
	"database:create": {"database:read", "regions:read", "sizes:read", "actions:read"},
	"database:update": {"database:read", "regions:read", "sizes:read", "actions:read"},
	"database:delete": {"database:read", "regions:read", "sizes:read", "actions:read"},

	"kubernetes:read":           {"regions:read", "sizes:read", "actions:read"},
	"kubernetes:create":         {"kubernetes:read", "regions:read", "sizes:read", "actions:read"},
	"kubernetes:update":         {"kubernetes:read", "regions:read", "sizes:read", "actions:read"},
	"kubernetes:delete":         {"kubernetes:read", "regions:read", "sizes:read", "actions:read"},
	"kubernetes:access_cluster": {"kubernetes:read", "regions:read", "sizes:read", "actions:read"},
}

// lookupPaths returns the collections the proxy itself reads for the key:
// the listings and counts its lookup checks need. They are the paths
// proxy.gather fetches.
func lookupPaths(k *config.Key) []string {
	var paths []string
	for name, path := range CountPaths {
		if countSection(k, name) {
			path, _, _ = strings.Cut(path, "?")
			paths = append(paths, path)
		}
	}
	if k.Droplets != nil {
		paths = append(paths, "/v2/droplets")
	}
	if k.Volumes != nil {
		paths = append(paths, "/v2/volumes")
	}
	if k.Databases != nil {
		paths = append(paths, "/v2/databases")
	}
	if k.Kubernetes != nil {
		paths = append(paths, "/v2/kubernetes/clusters")
	}
	// The budget check lists Droplets, volumes and sizes whichever of the
	// three sections asked for it. See budgetNeeds.
	if k.BudgetMonthlyUSD != nil && (k.Droplets != nil || k.Volumes != nil || k.Kubernetes != nil) {
		paths = append(paths, "/v2/droplets", "/v2/volumes", "/v2/sizes")
	}
	return paths
}

// countSection reports whether the key has the section a count belongs to.
func countSection(k *config.Key, name string) bool {
	switch name {
	case CountFirewalls:
		return k.Firewalls != nil
	case CountVPCs:
		return k.VPCs != nil
	case CountDomains:
		return k.Domains != nil
	case CountReservedIPs:
		return k.ReservedIPs != nil
	case CountLoadBalancers:
		return k.LoadBalancers != nil
	case CountProjects:
		return k.Projects != nil
	case CountDropletSnapshots, CountVolumeSnapshots:
		return k.Snapshots != nil
	}
	return false
}

// Scopes returns the DigitalOcean token scopes the key's policy needs,
// sorted. They are the scopes of every route the policy lets through and of
// the proxy's own lookups, plus the scopes DigitalOcean requires on a token
// next to those. key must come from a parsed config.
func Scopes(key *config.Key) []string {
	set := map[string]bool{}
	var grant func(name string)
	grant = func(name string) {
		if set[name] {
			return
		}
		set[name] = true
		for _, required := range scopeRequires[name] {
			grant(required)
		}
	}
	for _, r := range routes {
		if !hasSection(key, r.section) || (r.write && !writable(key, r.section)) {
			continue
		}
		for _, name := range r.scopes(key) {
			grant(name)
		}
	}
	for _, path := range lookupPaths(key) {
		if r, _ := Match("GET", path); r != nil {
			for _, name := range r.scopes(key) {
				grant(name)
			}
		}
	}
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
