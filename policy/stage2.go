package policy

import "github.com/josegonzalez/digitalocean-proxy/config"

var loadBalancerFields = []string{
	"name", "algorithm", "region", "size", "size_unit", "type", "forwarding_rules", "health_check", "sticky_sessions",
	"droplet_ids", "tag", "tags", "redirect_http_to_https", "enable_proxy_protocol", "enable_backend_keepalive",
	"vpc_uuid", "subnet_uuid", "disable_lets_encrypt_dns_records", "validate_only", "project_id",
	"http_idle_timeout_seconds", "firewall", "domains", "glb_settings", "target_load_balancer_ids", "network",
	"network_stack", "tls_cipher_policy", "ip", "manager_urn",
}

var loadBalancerSizes = map[string]int{"lb-small": 1, "lb-medium": 3, "lb-large": 6}

func init() {
	// Load balancers, and the certificate reads the provider makes for them.
	add("GET", "/v2/load_balancers", "load_balancers")
	add("GET", "/v2/load_balancers/{uuid}", "load_balancers")
	add("DELETE", "/v2/load_balancers/{uuid}", "load_balancers")
	add("GET", "/v2/certificates", "load_balancers")
	add("GET", "/v2/certificates/{uuid}", "load_balancers")
	add("POST", "/v2/load_balancers", "load_balancers", join(
		[]option{fields(loadBalancerFields...), static(loadBalancerStatic)},
		countLimit(CountLoadBalancers, func(k *config.Key) *int { return k.LoadBalancers.Max }),
	)...)
	add("PUT", "/v2/load_balancers/{uuid}", "load_balancers", fields(loadBalancerFields...), static(loadBalancerStatic))

	// Projects.
	for _, p := range []string{"/v2/projects", "/v2/projects/default", "/v2/projects/{uuid}", "/v2/projects/{uuid}/resources"} {
		add("GET", p, "projects")
	}
	add("POST", "/v2/projects", "projects", countLimit(CountProjects, func(k *config.Key) *int { return k.Projects.Max })...)
	addAll([]string{"PATCH", "PUT", "DELETE"}, "/v2/projects/{uuid}", "projects")
	add("POST", "/v2/projects/{uuid}/resources", "projects")

	// Snapshots. The Droplet snapshot action is with the Droplet actions.
	for _, p := range []string{"/v2/snapshots", "/v2/snapshots/{snapshot}", "/v2/droplets/{int}/snapshots", "/v2/volumes/{uuid}/snapshots"} {
		add("GET", p, "snapshots")
	}
	add("DELETE", "/v2/snapshots/{snapshot}", "snapshots", effect(func(r *Request, _ *State) *Effect {
		// Only a Droplet snapshot, which has a numeric ID, lowers the floor.
		if !integerRe.MatchString(r.Params[0]) {
			return nil
		}
		return &Effect{Kind: EffectSnapshotDown}
	}))
	add("POST", "/v2/volumes/{uuid}/snapshots", "snapshots", join(
		[]option{fields("volume_id", "name", "description", "tags")},
		countLimit(CountVolumeSnapshots, func(k *config.Key) *int { return k.Snapshots.MaxVolume }),
	)...)
}

func loadBalancerStatic(r *Request) *Rejection {
	l := r.Key.LoadBalancers
	typ := "REGIONAL"
	if r.has("type") {
		var rej *Rejection
		if typ, rej = r.str("type"); rej != nil {
			return rej
		}
	}
	if !contains(l.Types, typ) {
		return invalid("load balancer type %q is not allowed", typ)
	}
	if r.has("region") {
		if rej := regionAllowed(r, l.Regions); rej != nil {
			return rej
		}
	} else if typ != "GLOBAL" {
		return invalid("region is required for a %s load balancer", typ)
	}
	unit := 1
	switch {
	case r.has("size") && r.has("size_unit"):
		return invalid("size and size_unit can't both be set")
	case r.has("size_unit"):
		var rej *Rejection
		if unit, rej = r.integer("size_unit"); rej != nil {
			return rej
		}
		if unit < 1 {
			return invalid("size_unit must be at least 1")
		}
	case r.has("size"):
		size, rej := r.str("size")
		if rej != nil {
			return rej
		}
		mapped, ok := loadBalancerSizes[size]
		if !ok {
			return invalid("load balancer size %q is not known", size)
		}
		unit = mapped
	}
	if unit > *l.MaxSizeUnit {
		return invalid("load balancer size unit %d is over the limit of %d", unit, *l.MaxSizeUnit)
	}
	return nil
}
