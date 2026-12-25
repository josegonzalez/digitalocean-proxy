package policy

import (
	"bytes"
	"encoding/json"

	"github.com/josegonzalez/digitalocean-proxy/config"
)

func init() {
	// Always allowed.
	add("GET", "/v2/account", "", scopes("account:read"))
	add("GET", "/v2/sizes", "", scopes("sizes:read", "regions:read"))
	add("GET", "/v2/regions", "", scopes("regions:read"))
	add("GET", "/v2/images", "", scopes("image:read"))
	add("GET", "/v2/images/{slug}", "", scopes("image:read"))
	add("GET", "/v2/actions/{int}", "", scopes("actions:read"))

	// Droplets.
	for _, p := range []string{"/v2/droplets", "/v2/droplets/{int}", "/v2/droplets/{int}/actions", "/v2/droplets/{int}/actions/{int}"} {
		add("GET", p, "droplets", scopes("droplet:read"))
	}
	add("DELETE", "/v2/droplets/{int}", "droplets",
		scopes("droplet:delete"),
		needs(func(r *Request) Needs {
			n := Needs{}
			workerNeeds(r, &n)
			return n
		}),
		dynamic(notWorker),
	)
	add("POST", "/v2/droplets", "droplets",
		scopesUnlessCapped(func(k *config.Key) bool { return isZero(k.Droplets.Max) }, "droplet:create"),
		fields("name", "names", "region", "size", "image", "ssh_keys", "backups", "backup_policy", "ipv6",
			"private_networking", "public_networking", "monitoring", "user_data", "volumes", "tags", "vpc_uuid",
			"subnet_uuid", "with_droplet_agent", "gpu_partition_mode"),
		static(dropletCreateStatic), needs(dropletCreateNeeds), dynamic(dropletCreateDynamic),
	)
	add("POST", "/v2/droplets/{int}/actions", "droplets",
		scopesFor(dropletActionScopes),
		fields("type", "size", "disk", "image", "name", "backup_policy"),
		static(dropletActionStatic), needs(dropletActionNeeds), dynamic(dropletActionDynamic), effect(dropletActionEffect),
	)

	// Volumes.
	add("GET", "/v2/volumes", "volumes", scopes("block_storage:read"))
	add("GET", "/v2/volumes/{uuid}", "volumes", scopes("block_storage:read"))
	add("GET", "/v2/volumes/{uuid}/actions", "volumes", scopes("block_storage_action:read"))
	add("GET", "/v2/volumes/{uuid}/actions/{int}", "volumes", scopes("block_storage_action:read"))
	add("DELETE", "/v2/volumes/{uuid}", "volumes", scopes("block_storage:delete"))
	add("POST", "/v2/volumes", "volumes",
		scopesUnlessCapped(volumeCreateCapped, "block_storage:create"),
		fields("region", "name", "description", "size_gigabytes", "snapshot_id", "filesystem_type", "filesystem_label", "tags"),
		static(volumeCreateStatic), needs(volumeNeeds), dynamic(volumeCreateDynamic),
	)
	add("POST", "/v2/volumes/{uuid}/actions", "volumes",
		scopes("block_storage_action:create"),
		fields("type", "droplet_id", "size_gigabytes", "region"),
		static(volumeActionStatic), needs(volumeActionNeeds), dynamic(volumeActionDynamic), effect(volumeActionEffect),
	)

	// Firewalls.
	add("GET", "/v2/firewalls", "firewalls", scopes("firewall:read"))
	add("GET", "/v2/firewalls/{uuid}", "firewalls", scopes("firewall:read"))
	add("POST", "/v2/firewalls", "firewalls", join(
		[]option{scopesUnlessCapped(func(k *config.Key) bool { return isZero(k.Firewalls.Max) }, "firewall:create")},
		countLimit(CountFirewalls, func(k *config.Key) *int { return k.Firewalls.Max }),
	)...)
	addAll([]string{"PUT", "DELETE"}, "/v2/firewalls/{uuid}", "firewalls", perMethod("PUT", "firewall:update", "DELETE", "firewall:delete"))
	for _, sub := range []string{"droplets", "tags", "rules"} {
		addAll([]string{"POST", "DELETE"}, "/v2/firewalls/{uuid}/"+sub, "firewalls", scopes("firewall:update"))
	}

	// VPCs.
	for _, p := range []string{"/v2/vpcs", "/v2/vpcs/{uuid}", "/v2/vpcs/{uuid}/members"} {
		add("GET", p, "vpcs", scopes("vpc:read"))
	}
	add("POST", "/v2/vpcs", "vpcs", join(
		[]option{
			scopesUnlessCapped(func(k *config.Key) bool { return isZero(k.VPCs.Max) }, "vpc:create"),
			fields("name", "region", "description", "ip_range"), static(func(r *Request) *Rejection {
				return regionAllowed(r, r.Key.VPCs.Regions)
			}),
		},
		countLimit(CountVPCs, func(k *config.Key) *int { return k.VPCs.Max }),
	)...)
	addAll([]string{"PUT", "PATCH", "DELETE"}, "/v2/vpcs/{uuid}", "vpcs",
		perMethod("PUT", "vpc:update", "PATCH", "vpc:update", "DELETE", "vpc:delete"))

	// Domains and records.
	add("GET", "/v2/domains", "domains", scopes("domain:read"))
	add("POST", "/v2/domains", "domains", join(
		[]option{
			scopesUnlessCapped(func(k *config.Key) bool { return isZero(k.Domains.Max) }, "domain:create"),
			fields("name", "ip_address"), static(domainCreateStatic),
		},
		countLimit(CountDomains, func(k *config.Key) *int { return k.Domains.Max }),
	)...)
	addAll([]string{"GET", "DELETE"}, "/v2/domains/{domain}", "domains", static(domainNamed),
		perMethod("GET", "domain:read", "DELETE", "domain:delete"))
	add("GET", "/v2/domains/{domain}/records", "domains", static(domainNamed), scopes("domain:read"))
	add("POST", "/v2/domains/{domain}/records", "domains", static(domainNamed), scopes("domain:create", "domain:update"))
	addAll([]string{"GET", "PUT", "PATCH"}, "/v2/domains/{domain}/records/{int}", "domains", static(domainNamed),
		perMethod("GET", "domain:read", "PUT", "domain:update", "PATCH", "domain:update"))
	add("DELETE", "/v2/domains/{domain}/records/{int}", "domains", static(domainNamed), scopes("domain:delete", "domain:update"))

	// Reserved IPs, under both names.
	for _, base := range []string{"/v2/reserved_ips", "/v2/floating_ips"} {
		for _, p := range []string{"", "/{ip}", "/{ip}/actions", "/{ip}/actions/{int}"} {
			add("GET", base+p, "reserved_ips", scopes("reserved_ip:read"))
		}
		add("POST", base, "reserved_ips", join(
			[]option{
				scopesUnlessCapped(func(k *config.Key) bool { return isZero(k.ReservedIPs.Max) }, "reserved_ip:create"),
				fields("region", "project_id"), static(func(r *Request) *Rejection {
					return regionAllowed(r, r.Key.ReservedIPs.Regions)
				}),
			},
			countLimit(CountReservedIPs, func(k *config.Key) *int { return k.ReservedIPs.Max }),
		)...)
		add("DELETE", base+"/{ip}", "reserved_ips", scopes("reserved_ip:delete"))
		add("POST", base+"/{ip}/actions", "reserved_ips", scopes("reserved_ip:update"), fields("type", "droplet_id"), static(func(r *Request) *Rejection {
			typ, rej := r.str("type")
			if rej != nil {
				return rej
			}
			if typ != "assign" && typ != "unassign" {
				return forbidden("reserved IP action %q is not allowed", typ)
			}
			return nil
		}))
	}

	// SSH keys.
	add("GET", "/v2/account/keys", "ssh_keys", scopes("ssh_key:read"))
	add("GET", "/v2/account/keys/{fingerprint}", "ssh_keys", scopes("ssh_key:read"))
	add("POST", "/v2/account/keys", "ssh_keys", write(), scopes("ssh_key:create"))
	addAll([]string{"PUT", "DELETE"}, "/v2/account/keys/{fingerprint}", "ssh_keys", write(),
		perMethod("PUT", "ssh_key:update", "DELETE", "ssh_key:delete"))

	// Tags.
	add("GET", "/v2/tags", "tags", scopes("tag:read"))
	add("GET", "/v2/tags/{tag}", "tags", scopes("tag:read"))
	add("POST", "/v2/tags", "tags", write(), scopes("tag:create"))
	add("DELETE", "/v2/tags/{tag}", "tags", write(), scopes("tag:delete"))
	addAll([]string{"POST", "DELETE"}, "/v2/tags/{tag}/resources", "tags", write(),
		perMethod("POST", "tag:create", "DELETE", "tag:delete"))
}

// dropletActionScopes returns the scopes of the Droplet actions the key can
// reach. Resize also needs droplet:create and rebuild droplet:admin. The
// snapshot action needs image:create, and is only reachable with a snapshots
// section that allows at least one Droplet snapshot.
func dropletActionScopes(k *config.Key) []string {
	out := []string{"droplet:update", "droplet:create", "droplet:admin"}
	if k.Snapshots != nil && !isZero(k.Snapshots.MaxDroplet) {
		out = append(out, "image:create")
	}
	return out
}

// volumeCreateCapped reports whether no volume create can pass: the section
// allows no volume, or every region a class can use has a total of 0 GB.
func volumeCreateCapped(k *config.Key) bool {
	v := k.Volumes
	if isZero(v.Max) {
		return true
	}
	for _, c := range v.Classes {
		for _, region := range c.Regions {
			limit, ok := v.RegionLimits[region]
			if !ok || !isZero(limit.MaxTotalGB) {
				return false
			}
		}
	}
	return true
}

// regionAllowed checks a required region field against an allowlist.
func regionAllowed(r *Request, allowed []string) *Rejection {
	region, rej := r.str("region")
	if rej != nil {
		return rej
	}
	if !contains(allowed, region) {
		return invalid("region %q is not allowed", region)
	}
	return nil
}

func domainCreateStatic(r *Request) *Rejection {
	name, rej := r.str("name")
	if rej != nil {
		return rej
	}
	if names := r.Key.Domains.Names; names != nil && !contains(names, name) {
		return invalid("domain %q is not allowed", name)
	}
	return nil
}

func domainNamed(r *Request) *Rejection {
	if names := r.Key.Domains.Names; names != nil && !contains(names, r.Params[0]) {
		return forbidden("domain %q is not allowed", r.Params[0])
	}
	return nil
}

// imageString reads an image given as a JSON string or integer.
func imageString(raw json.RawMessage) (string, *Rejection) {
	trimmed := bytes.TrimSpace(raw)
	if integerRe.Match(trimmed) {
		return string(trimmed), nil
	}
	return rawString(raw, "image")
}

func notWorker(r *Request, st *State) *Rejection {
	if workers(r, st)[r.Params[0]] {
		return forbidden("Droplet %s is a Kubernetes worker node", r.Params[0])
	}
	return nil
}

func findDroplet(r *Request, st *State) (*Droplet, *Rejection) {
	for i := range st.Droplets {
		if st.Droplets[i].ID == r.Params[0] {
			return &st.Droplets[i], nil
		}
	}
	return nil, invalid("Droplet %s is not in the team's Droplet listing", r.Params[0])
}

// dropletCount returns how many Droplets to create.
func dropletCount(r *Request) int {
	if !r.has("names") {
		return 1
	}
	var names []json.RawMessage
	_ = json.Unmarshal(r.Body["names"], &names)
	return len(names)
}

func dropletCreateStatic(r *Request) *Rejection {
	d := r.Key.Droplets
	if r.has("name") == r.has("names") {
		return invalid("exactly one of name and names is required")
	}
	if r.has("names") {
		var names []json.RawMessage
		if err := json.Unmarshal(r.Body["names"], &names); err != nil || len(names) == 0 {
			return invalid("names must be a non-empty list")
		}
	}
	size, rej := r.str("size")
	if rej != nil {
		return rej
	}
	limit, ok := d.Sizes[size]
	if !ok {
		return invalid("Droplet size %q is not allowed", size)
	}
	region, rej := r.str("region")
	if rej != nil {
		return rej
	}
	if !contains(limit.Regions, region) {
		return invalid("region %q is not allowed for Droplet size %q", region, size)
	}
	if !r.has("image") {
		return invalid("image is required")
	}
	image, rej := imageString(r.Body["image"])
	if rej != nil {
		return rej
	}
	if !contains(limit.Images, image) {
		return invalid("image %q is not allowed for Droplet size %q", image, size)
	}
	if r.has("backups") {
		backups, rej := r.boolean("backups")
		if rej != nil {
			return rej
		}
		if backups && !d.Backups {
			return invalid("backups are not allowed")
		}
	}
	if r.has("backup_policy") && !d.Backups {
		return invalid("backups are not allowed")
	}
	return nil
}

func dropletCreateNeeds(r *Request) Needs {
	n := Needs{Droplets: true}
	workerNeeds(r, &n)
	budgetNeeds(r, &n)
	return n
}

// sizeCount returns how many counted Droplets hold a slot in size.
func sizeCount(droplets []Droplet, size string) int {
	count := 0
	for _, d := range droplets {
		if contains(d.Sizes, size) {
			count++
		}
	}
	return count
}

func dropletCreateDynamic(r *Request, st *State) *Rejection {
	d := r.Key.Droplets
	size := r.s("size")
	n := dropletCount(r)
	counted := countedDroplets(r, st)
	if have, limit := sizeCount(counted, size), *d.Sizes[size].Max; have+n > limit {
		return invalid("Droplet size %q: %d exist, %d requested and the limit is %d", size, have, n, limit)
	}
	if d.Max != nil && len(counted)+n > *d.Max {
		return invalid("Droplets: %d exist, %d requested and the limit is %d", len(counted), n, *d.Max)
	}
	return budgetCheck(r, st, func() (float64, *Rejection) {
		p, rej := price(st, size)
		return p * float64(n), rej
	})
}

var simpleDropletActions = []string{
	"power_on", "power_off", "shutdown", "reboot", "power_cycle", "rename",
	"enable_ipv6", "enable_private_networking", "disable_backups",
}

func dropletActionStatic(r *Request) *Rejection {
	typ, rej := r.str("type")
	if rej != nil {
		return rej
	}
	switch {
	case contains(simpleDropletActions, typ):
		return nil
	case typ == "resize":
		size, rej := r.str("size")
		if rej != nil {
			return rej
		}
		if _, ok := r.Key.Droplets.Sizes[size]; !ok {
			return invalid("Droplet size %q is not allowed", size)
		}
		return nil
	case typ == "rebuild":
		if !r.has("image") {
			return invalid("image is required")
		}
		_, rej := imageString(r.Body["image"])
		return rej
	case typ == "enable_backups" || typ == "change_backup_policy":
		if !r.Key.Droplets.Backups {
			return forbidden("backups are not allowed")
		}
		return nil
	case typ == "snapshot":
		if r.Key.Snapshots == nil {
			return forbidden("the snapshots section is not in this key's policy")
		}
		return nil
	}
	return forbidden("Droplet action %q is not allowed", typ)
}

func dropletActionNeeds(r *Request) Needs {
	n := Needs{}
	switch r.s("type") {
	case "resize":
		n.Droplets = true
		budgetNeeds(r, &n)
	case "rebuild":
		n.Droplets = true
	case "snapshot":
		n.Counts = []string{CountDropletSnapshots}
	}
	workerNeeds(r, &n)
	return n
}

func dropletActionDynamic(r *Request, st *State) *Rejection {
	if rej := notWorker(r, st); rej != nil {
		return rej
	}
	switch r.s("type") {
	case "resize":
		return dropletResize(r, st)
	case "rebuild":
		d, rej := findDroplet(r, st)
		if rej != nil {
			return rej
		}
		image, _ := imageString(r.Body["image"])
		for _, size := range d.Sizes {
			limit, ok := r.Key.Droplets.Sizes[size]
			if !ok {
				return invalid("Droplet %s has size %q, which is not in the policy", d.ID, size)
			}
			if !contains(limit.Images, image) {
				return invalid("image %q is not allowed for Droplet size %q", image, size)
			}
		}
	case "snapshot":
		return overCount(CountDropletSnapshots, r.Key.Snapshots.MaxDroplet, st)
	}
	return nil
}

func dropletResize(r *Request, st *State) *Rejection {
	d, rej := findDroplet(r, st)
	if rej != nil {
		return rej
	}
	size := r.s("size")
	limit := r.Key.Droplets.Sizes[size]
	if d.Region == "" {
		return invalid("Droplet %s has no region in the listing", d.ID)
	}
	if !contains(limit.Regions, d.Region) {
		return invalid("region %q is not allowed for Droplet size %q", d.Region, size)
	}
	if !contains(d.Sizes, size) {
		if have := sizeCount(countedDroplets(r, st), size); have+1 > *limit.Max {
			return invalid("Droplet size %q: %d exist and the limit is %d", size, have, *limit.Max)
		}
	}
	return budgetCheck(r, st, func() (float64, *Rejection) {
		current, rej := maxPrice(st, d.Sizes)
		if rej != nil {
			return 0, rej
		}
		target, rej := price(st, size)
		return target - current, rej
	})
}

func dropletActionEffect(r *Request, _ *State) *Effect {
	switch r.s("type") {
	case "resize":
		return &Effect{Kind: EffectDropletSize, ID: r.Params[0], Value: r.s("size")}
	case "snapshot":
		return &Effect{Kind: EffectSnapshotUp}
	}
	return nil
}

// classFor returns the class a volume of gb gigabytes counts in, or nil when
// it is larger than every class.
func classFor(v *config.Volumes, gb int) *config.VolumeClass {
	for _, c := range v.Classes {
		if gb <= *c.MaxSizeGB {
			return c
		}
	}
	return nil
}

// holds reports whether a volume has a slot in class.
func holds(v *config.Volumes, vol *Volume, class *config.VolumeClass) bool {
	for _, gb := range vol.GBs {
		if classFor(v, gb) == class {
			return true
		}
	}
	return false
}

func classCount(v *config.Volumes, st *State, class *config.VolumeClass) int {
	count := 0
	for i := range st.Volumes {
		if holds(v, &st.Volumes[i], class) {
			count++
		}
	}
	return count
}

func regionTotal(st *State, region string) int {
	total := 0
	for _, vol := range st.Volumes {
		if vol.Region == region {
			total += maxInt(vol.GBs)
		}
	}
	return total
}

// volumeSize checks size_gigabytes and returns the class it fits.
func volumeSize(r *Request) (*config.VolumeClass, *Rejection) {
	gb, rej := r.integer("size_gigabytes")
	if rej != nil {
		return nil, rej
	}
	if gb < 1 {
		return nil, invalid("size_gigabytes must be at least 1")
	}
	class := classFor(r.Key.Volumes, gb)
	if class == nil {
		return nil, invalid("a volume of %d GB fits no size class", gb)
	}
	return class, nil
}

func volumeCreateStatic(r *Request) *Rejection {
	if r.has("snapshot_id") {
		id, rej := r.str("snapshot_id")
		if rej != nil {
			return rej
		}
		if id != "" {
			return invalid("volumes can't be created from a snapshot")
		}
	}
	class, rej := volumeSize(r)
	if rej != nil {
		return rej
	}
	region, rej := r.str("region")
	if rej != nil {
		return rej
	}
	if !contains(class.Regions, region) {
		return invalid("region %q is not allowed for a volume of this size", region)
	}
	return nil
}

func volumeNeeds(r *Request) Needs {
	n := Needs{Volumes: true}
	budgetNeeds(r, &n)
	return n
}

func regionLimit(r *Request, st *State, region string, added int) *Rejection {
	limit, ok := r.Key.Volumes.RegionLimits[region]
	if !ok || added <= 0 {
		return nil
	}
	if total := regionTotal(st, region); total+added > *limit.MaxTotalGB {
		return invalid("volumes in %s: %d GB exist, %d GB requested and the limit is %d GB", region, total, added, *limit.MaxTotalGB)
	}
	return nil
}

func volumeCreateDynamic(r *Request, st *State) *Rejection {
	v := r.Key.Volumes
	gb := r.n("size_gigabytes")
	class := classFor(v, gb)
	if have := classCount(v, st, class); have+1 > *class.Max {
		return invalid("volumes up to %d GB: %d exist and the limit is %d", *class.MaxSizeGB, have, *class.Max)
	}
	if v.Max != nil && len(st.Volumes)+1 > *v.Max {
		return invalid("volumes: %d exist and the limit is %d", len(st.Volumes), *v.Max)
	}
	if rej := regionLimit(r, st, r.s("region"), gb); rej != nil {
		return rej
	}
	return budgetCheck(r, st, func() (float64, *Rejection) {
		return float64(gb) * r.Config.VolumePrice, nil
	})
}

func volumeActionStatic(r *Request) *Rejection {
	typ, rej := r.str("type")
	if rej != nil {
		return rej
	}
	switch typ {
	case "attach", "detach":
		return nil
	case "resize":
		_, rej := volumeSize(r)
		return rej
	}
	return forbidden("volume action %q is not allowed", typ)
}

func volumeActionNeeds(r *Request) Needs {
	if r.s("type") != "resize" {
		return Needs{}
	}
	return volumeNeeds(r)
}

func volumeActionDynamic(r *Request, st *State) *Rejection {
	if r.s("type") != "resize" {
		return nil
	}
	v := r.Key.Volumes
	var vol *Volume
	for i := range st.Volumes {
		if st.Volumes[i].ID == r.Params[0] {
			vol = &st.Volumes[i]
		}
	}
	if vol == nil {
		return invalid("volume %s is not in the team's volume listing", r.Params[0])
	}
	gb := r.n("size_gigabytes")
	class := classFor(v, gb)
	if !contains(class.Regions, vol.Region) {
		return invalid("region %q is not allowed for a volume of this size", vol.Region)
	}
	if !holds(v, vol, class) {
		if have := classCount(v, st, class); have+1 > *class.Max {
			return invalid("volumes up to %d GB: %d exist and the limit is %d", *class.MaxSizeGB, have, *class.Max)
		}
	}
	added := gb - maxInt(vol.GBs)
	if rej := regionLimit(r, st, vol.Region, added); rej != nil {
		return rej
	}
	return budgetCheck(r, st, func() (float64, *Rejection) {
		return float64(added) * r.Config.VolumePrice, nil
	})
}

func volumeActionEffect(r *Request, _ *State) *Effect {
	if r.s("type") != "resize" {
		return nil
	}
	return &Effect{Kind: EffectVolumeGB, ID: r.Params[0], Value: string(bytes.TrimSpace(r.Body["size_gigabytes"]))}
}
