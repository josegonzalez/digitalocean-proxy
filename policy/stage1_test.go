package policy

import (
	"testing"
)

var dropletBody = map[string]any{"name": "a", "size": small, "region": "nyc3", "image": "ubuntu-24-04-x64"}

func dc(kv ...any) string { return obj(dropletBody, kv...) }

// dpol builds a droplets section with the example sizes and the given extras.
func dpol(extra string) string {
	return "{" + extra + "regions: [nyc3], images: [ubuntu-24-04-x64], sizes: {s-1vcpu-1gb: {max: 2}, s-1vcpu-2gb: {max: 1}}}"
}

const perSize = "{regions: [nyc3], images: [ubuntu-24-04-x64], sizes: {s-1vcpu-1gb: {max: 2, regions: [nyc3, sfo3], images: [ubuntu-24-04-x64, debian-12-x64]}, s-1vcpu-2gb: {max: 1}}}"

func droplets(d ...Droplet) *State { return &State{Droplets: d} }

func TestDropletCreate(t *testing.T) {
	full := `{"name":"a","size":"s-1vcpu-1gb","region":"nyc3","image":"ubuntu-24-04-x64","backups":false,"ssh_keys":[123,"aa:bb"],"tags":["t"]}`
	names := dc("name", nil, "names", []string{"a", "b"})
	run(t, stage1, []tc{
		{name: "one existing", method: "POST", path: "/v2/droplets", body: full, st: droplets(dr(small)...)},
		{name: "tags section absent", over: map[string]string{"tags": "-"}, method: "POST", path: "/v2/droplets", body: full, st: droplets(dr(small)...)},
		{name: "size full", method: "POST", path: "/v2/droplets", body: full, st: droplets(dr(small, small)...), want: 422},
		{name: "names none existing", method: "POST", path: "/v2/droplets", body: names},
		{name: "names one existing", method: "POST", path: "/v2/droplets", body: names, st: droplets(dr(small)...), want: 422},
		{name: "name and names", method: "POST", path: "/v2/droplets", body: dc("names", []string{"a"}), want: 422},
		{name: "neither name nor names", method: "POST", path: "/v2/droplets", body: dc("name", nil), want: 422},
		{name: "empty names", method: "POST", path: "/v2/droplets", body: dc("name", nil, "names", []string{}), want: 422},
		{name: "size not listed", method: "POST", path: "/v2/droplets", body: dc("size", huge), want: 422},
		{name: "region not listed", method: "POST", path: "/v2/droplets", body: dc("region", "sfo3"), want: 422},
		{name: "image not listed", method: "POST", path: "/v2/droplets", body: dc("image", "debian-12-x64"), want: 422},
		{name: "numeric image not listed", method: "POST", path: "/v2/droplets", body: dc("image", 12345), want: 422},
		{name: "numeric image listed", over: map[string]string{"droplets": `{regions: [nyc3], images: [ubuntu-24-04-x64, "12345"], sizes: {s-1vcpu-1gb: {max: 2}}}`},
			method: "POST", path: "/v2/droplets", body: dc("image", 12345)},
		{name: "backups true", method: "POST", path: "/v2/droplets", body: dc("backups", true), want: 422},
		{name: "backup policy", method: "POST", path: "/v2/droplets", body: dc("backup_policy", map[string]string{"plan": "weekly"}), want: 422},
		{name: "backups allowed", over: map[string]string{"droplets": dpol("backups: true, ")}, method: "POST", path: "/v2/droplets",
			body: dc("backups", true, "backup_policy", map[string]string{"plan": "weekly"})},
		{name: "unknown field", method: "POST", path: "/v2/droplets", body: dc("foo", 1), want: 422, reason: "foo"},
		{name: "size wrong type", method: "POST", path: "/v2/droplets", body: dc("size", 5), want: 422},
		{name: "backups wrong type", method: "POST", path: "/v2/droplets", body: dc("backups", "false"), want: 422},
		{name: "wrong content type", method: "POST", path: "/v2/droplets", body: dc(), ctype: "text/plain", want: 422},

		{name: "per size: other region and image", over: map[string]string{"droplets": perSize}, method: "POST", path: "/v2/droplets",
			body: dc("region", "sfo3", "image", "debian-12-x64")},
		{name: "per size: default region", over: map[string]string{"droplets": perSize}, method: "POST", path: "/v2/droplets",
			body: dc("size", large, "region", "sfo3"), want: 422},
		{name: "per size: default image", over: map[string]string{"droplets": perSize}, method: "POST", path: "/v2/droplets",
			body: dc("size", large, "image", "debian-12-x64"), want: 422},

		{name: "overall cap", over: map[string]string{"droplets": dpol("max: 2, ")}, method: "POST", path: "/v2/droplets",
			body: dc(), st: droplets(dr(small, large)...), want: 422},
		{name: "no overall cap", over: map[string]string{"droplets": dpol("")}, method: "POST", path: "/v2/droplets",
			body: dc(), st: droplets(dr(small, large)...)},
		{name: "unlisted sizes count toward the cap", over: map[string]string{"droplets": dpol("max: 3, ")}, method: "POST", path: "/v2/droplets",
			body: dc(), st: droplets(dr(huge, huge, small)...), want: 422},
	})
}

func TestDropletActions(t *testing.T) {
	action := "/v2/droplets/1/actions"
	resize := `{"type":"resize","size":"s-1vcpu-2gb","disk":false}`
	sfo := []Droplet{{ID: "1", Sizes: []string{small}, Region: "sfo3"}}
	noRegion := []Droplet{{ID: "1", Sizes: []string{small}}}
	per := map[string]string{"droplets": perSize}
	run(t, stage1, []tc{
		{name: "reboot", method: "POST", path: action, body: `{"type":"reboot"}`},
		{name: "private networking", method: "POST", path: action, body: `{"type":"enable_private_networking"}`},
		{name: "rename", method: "POST", path: action, body: `{"type":"rename","name":"b"}`},
		{name: "resize", method: "POST", path: action, body: resize, st: droplets(dr(small)...)},
		{name: "resize into a full size", method: "POST", path: action, body: resize, st: droplets(dr(small, large)...), want: 422},
		{name: "resize to its own size", method: "POST", path: "/v2/droplets/2/actions", body: resize, st: droplets(dr(small, large)...)},
		{name: "resize to an unlisted size", method: "POST", path: action, body: `{"type":"resize","size":"s-8vcpu-16gb"}`, want: 422},
		{name: "rebuild to an unlisted image", method: "POST", path: action, body: `{"type":"rebuild","image":"debian-12-x64"}`, st: droplets(dr(small)...), want: 422},
		{name: "rebuild to a numeric image", method: "POST", path: action, body: `{"type":"rebuild","image":999}`, st: droplets(dr(small)...), want: 422},
		{name: "rebuild", method: "POST", path: action, body: `{"type":"rebuild","image":"ubuntu-24-04-x64"}`, st: droplets(dr(small)...)},
		{name: "enable backups", method: "POST", path: action, body: `{"type":"enable_backups"}`, want: 403},
		{name: "change backup policy", method: "POST", path: action, body: `{"type":"change_backup_policy"}`, want: 403},
		{name: "restore", method: "POST", path: action, body: `{"type":"restore"}`, want: 403},
		{name: "bogus", method: "POST", path: action, body: `{"type":"bogus"}`, want: 403},
		{name: "snapshot without the section", method: "POST", path: action, body: `{"type":"snapshot","name":"s"}`, want: 403},
		{name: "enable backups when allowed", over: map[string]string{"droplets": dpol("backups: true, ")}, method: "POST", path: action, body: `{"type":"enable_backups"}`},
		{name: "type missing", method: "POST", path: action, body: `{}`, want: 422},

		{name: "per size: resize in another region", over: per, method: "POST", path: action, body: resize, st: droplets(sfo...), want: 422},
		{name: "per size: resize ignores the image", over: per, method: "POST", path: action, body: resize, st: droplets(dr(small)...)},
		{name: "per size: resize without a region", over: per, method: "POST", path: action, body: resize, st: droplets(noRegion...), want: 422},
		{name: "per size: rebuild", over: per, method: "POST", path: action, body: `{"type":"rebuild","image":"debian-12-x64"}`, st: droplets(dr(small)...)},
		{name: "per size: rebuild on the default list", over: per, method: "POST", path: action, body: `{"type":"rebuild","image":"debian-12-x64"}`, st: droplets(dr(large)...), want: 422},
		{name: "per size: rebuild of an unlisted size", over: per, method: "POST", path: action, body: `{"type":"rebuild","image":"debian-12-x64"}`, st: droplets(dr(huge)...), want: 422},
		{name: "resize of an unknown Droplet", over: per, method: "POST", path: "/v2/droplets/999/actions", body: resize, st: droplets(dr(small)...), want: 422},
		{name: "rebuild of an unknown Droplet", over: per, method: "POST", path: "/v2/droplets/999/actions", body: `{"type":"rebuild","image":"debian-12-x64"}`, st: droplets(dr(small)...), want: 422},
	})
}

var volumeBody = map[string]any{"name": "v", "region": "nyc3", "size_gigabytes": 30, "snapshot_id": "", "tags": []string{"t"}}

func vc(kv ...any) string { return obj(volumeBody, kv...) }

func volumes(gbs ...int) *State { return &State{Volumes: vols(gbs...)} }

func TestVolumeCreate(t *testing.T) {
	noLimits := "{max: 3, regions: [nyc3], classes: [{max_size_gb: 50, max: 2}, {max_size_gb: 100, max: 1}]}"
	classRegions := "{regions: [nyc3], classes: [{max_size_gb: 50, max: 2, regions: [nyc3, sfo3]}, {max_size_gb: 100, max: 1}]}"
	run(t, stage1, []tc{
		{name: "one existing", method: "POST", path: "/v2/volumes", body: vc(), st: volumes(40)},
		{name: "class full", method: "POST", path: "/v2/volumes", body: vc(), st: volumes(10, 10), want: 422},
		{name: "larger class", method: "POST", path: "/v2/volumes", body: vc("size_gigabytes", 80)},
		{name: "larger class full", method: "POST", path: "/v2/volumes", body: vc("size_gigabytes", 80), st: volumes(60), want: 422},
		{name: "fits no class", method: "POST", path: "/v2/volumes", body: vc("size_gigabytes", 101), want: 422},
		{name: "zero size", method: "POST", path: "/v2/volumes", body: vc("size_gigabytes", 0), want: 422},
		{name: "region not listed", method: "POST", path: "/v2/volumes", body: vc("region", "sfo3"), want: 422},
		{name: "from a snapshot", method: "POST", path: "/v2/volumes", body: vc("snapshot_id", "x"), want: 422},
		{name: "size as a string", method: "POST", path: "/v2/volumes", body: vc("size_gigabytes", "30"), want: 422},
		{name: "size as a fraction", method: "POST", path: "/v2/volumes", body: vc("size_gigabytes", 30.5), want: 422},
		{name: "overall cap", over: map[string]string{"volumes": "{max: 2, regions: [nyc3], classes: [{max_size_gb: 50, max: 2}, {max_size_gb: 100, max: 1}]}"},
			method: "POST", path: "/v2/volumes", body: vc("size_gigabytes", 10), st: volumes(10, 60), want: 422},
		{name: "region total over", method: "POST", path: "/v2/volumes", body: vc(), st: volumes(50, 80), want: 422},
		{name: "region total at the limit", method: "POST", path: "/v2/volumes", body: vc("size_gigabytes", 20), st: volumes(50, 80)},
		{name: "no region limits", over: map[string]string{"volumes": noLimits}, method: "POST", path: "/v2/volumes", body: vc(), st: volumes(50, 80)},

		{name: "class regions: small in sfo3", over: map[string]string{"volumes": classRegions}, method: "POST", path: "/v2/volumes", body: vc("region", "sfo3")},
		{name: "class regions: large in sfo3", over: map[string]string{"volumes": classRegions}, method: "POST", path: "/v2/volumes",
			body: vc("region", "sfo3", "size_gigabytes", 80), want: 422},

		{name: "oversized: overall cap", over: map[string]string{"volumes": "{max: 2, regions: [nyc3], classes: [{max_size_gb: 50, max: 2}, {max_size_gb: 100, max: 1}]}"},
			method: "POST", path: "/v2/volumes", body: vc("size_gigabytes", 10), st: volumes(500, 10), want: 422, reason: "volumes: 2 exist"},
		{name: "oversized: region total", method: "POST", path: "/v2/volumes", body: vc("size_gigabytes", 10), st: volumes(500, 10), want: 422, reason: "510 GB exist"},
		{name: "oversized: in no class", over: map[string]string{"volumes": noLimits}, method: "POST", path: "/v2/volumes", body: vc("size_gigabytes", 10), st: volumes(500, 10)},
	})
}

func TestVolumeActions(t *testing.T) {
	action := "/v2/volumes/" + vid(1) + "/actions"
	resize := func(gb int) string {
		return obj(map[string]any{"type": "resize", "size_gigabytes": gb, "region": "nyc3"})
	}
	classRegions := map[string]string{"volumes": "{regions: [nyc3], classes: [{max_size_gb: 50, max: 2, regions: [nyc3, sfo3]}, {max_size_gb: 100, max: 1}]}"}
	sfo := &State{Volumes: []Volume{{ID: vid(1), GBs: []int{30}, Region: "sfo3"}}}
	run(t, stage1, []tc{
		{name: "attach", method: "POST", path: action, body: `{"type":"attach","droplet_id":1}`},
		{name: "bogus", method: "POST", path: action, body: `{"type":"bogus"}`, want: 403},
		{name: "resize in its class", method: "POST", path: action, body: resize(40), st: volumes(20)},
		{name: "resize into a full class", method: "POST", path: action, body: resize(70), st: volumes(20, 60), want: 422},
		{name: "resize into a free class", method: "POST", path: action, body: resize(70), st: volumes(20)},
		{name: "resize past every class", method: "POST", path: action, body: resize(101), st: volumes(20), want: 422},
		{name: "resize over the region total", method: "POST", path: "/v2/volumes/" + vid(2) + "/actions", body: resize(50), st: volumes(50, 40, 60), want: 422, reason: "150 GB exist"},
		{name: "resize of an unknown volume", method: "POST", path: "/v2/volumes/" + vid(9) + "/actions", body: resize(40), st: volumes(20), want: 422},
		{name: "class regions: resize in sfo3", over: classRegions, method: "POST", path: action, body: resize(80), st: sfo, want: 422},
		{name: "class regions: resize in nyc3", over: classRegions, method: "POST", path: action, body: resize(80), st: volumes(30)},
	})
}

func TestCountLimits(t *testing.T) {
	vpc := `{"name":"v","region":"nyc3"}`
	run(t, stage1, []tc{
		{name: "firewall at the limit", method: "POST", path: "/v2/firewalls", body: `{}`, st: counts(CountFirewalls, 2), want: 422},
		{name: "firewall under the limit", method: "POST", path: "/v2/firewalls", body: `{}`, st: counts(CountFirewalls, 1)},
		{name: "vpc at the limit", method: "POST", path: "/v2/vpcs", body: vpc, st: counts(CountVPCs, 2), want: 422},
		{name: "vpc under the limit", method: "POST", path: "/v2/vpcs", body: vpc, st: counts(CountVPCs, 1)},
		{name: "vpc region", method: "POST", path: "/v2/vpcs", body: `{"name":"v","region":"sfo3"}`, want: 422},
		{name: "reserved ip at the limit", method: "POST", path: "/v2/reserved_ips", body: `{"region":"nyc3"}`, st: counts(CountReservedIPs, 1), want: 422},
		{name: "reserved ip under the limit", method: "POST", path: "/v2/reserved_ips", body: `{"region":"nyc3"}`},
		{name: "reserved ip region", method: "POST", path: "/v2/reserved_ips", body: `{"region":"sfo3"}`, want: 422},
		{name: "reserved ip by droplet", method: "POST", path: "/v2/reserved_ips", body: `{"droplet_id":1}`, want: 422},
		{name: "floating ip at the limit", method: "POST", path: "/v2/floating_ips", body: `{"region":"nyc3"}`, st: counts(CountReservedIPs, 1), want: 422},
		{name: "floating ip under the limit", method: "POST", path: "/v2/floating_ips", body: `{"region":"nyc3"}`},
		{name: "floating ip region", method: "POST", path: "/v2/floating_ips", body: `{"region":"sfo3"}`, want: 422},
		{name: "domain at the limit", method: "POST", path: "/v2/domains", body: `{"name":"agents.example.com"}`, st: counts(CountDomains, 1), want: 422},
		{name: "domain under the limit", method: "POST", path: "/v2/domains", body: `{"name":"agents.example.com"}`},
		{name: "domain without names", over: map[string]string{"domains": "{max: 2}"}, method: "POST", path: "/v2/domains", body: `{"name":"x.com"}`, st: counts(CountDomains, 1)},
		{name: "domain without names at the limit", over: map[string]string{"domains": "{max: 2}"}, method: "POST", path: "/v2/domains", body: `{"name":"x.com"}`, st: counts(CountDomains, 2), want: 422},
		{name: "firewalls max 0: read", over: map[string]string{"firewalls": "{max: 0}"}, method: "GET", path: "/v2/firewalls"},
		{name: "firewalls max 0: delete", over: map[string]string{"firewalls": "{max: 0}"}, method: "DELETE", path: "/v2/firewalls/" + uuid1},
		{name: "firewalls max 0: create", over: map[string]string{"firewalls": "{max: 0}"}, method: "POST", path: "/v2/firewalls", body: `{}`, want: 422},
	})
}

func TestRoutes(t *testing.T) {
	run(t, stage1, []tc{
		{name: "reserved ip assign", method: "POST", path: "/v2/reserved_ips/1.2.3.4/actions", body: `{"type":"assign","droplet_id":1}`},
		{name: "reserved ip bogus", method: "POST", path: "/v2/reserved_ips/1.2.3.4/actions", body: `{"type":"bogus"}`, want: 403},
		{name: "floating ip assign", method: "POST", path: "/v2/floating_ips/1.2.3.4/actions", body: `{"type":"assign","droplet_id":1}`},
		{name: "floating ip bogus", method: "POST", path: "/v2/floating_ips/1.2.3.4/actions", body: `{"type":"bogus"}`, want: 403},

		{name: "apps", method: "GET", path: "/v2/apps", want: 403},
		{name: "bulk droplet delete", method: "DELETE", path: "/v2/droplets", want: 403},
		{name: "bulk droplet actions", method: "POST", path: "/v2/droplets/actions", want: 403},
		{name: "droplet autoscale", method: "GET", path: "/v2/droplets/autoscale", want: 403},
		{name: "droplet with a name for an id", method: "GET", path: "/v2/droplets/abc", want: 403},
		{name: "bulk volume actions", method: "POST", path: "/v2/volumes/actions", want: 403},
		{name: "droplet backups", method: "GET", path: "/v2/droplets/1/backups", want: 403},
		{name: "certificates without load balancers", method: "GET", path: "/v2/certificates", want: 403},

		{name: "absent section", over: map[string]string{"volumes": "-"}, method: "GET", path: "/v2/volumes", want: 403},

		{name: "domain not named", method: "POST", path: "/v2/domains", body: `{"name":"evil.com"}`, want: 422},
		{name: "duplicate domain name", method: "POST", path: "/v2/domains", body: `{"name":"agents.example.com","name":"evil.com"}`, want: 422},
		{name: "records of a domain not named", method: "GET", path: "/v2/domains/evil.com/records", want: 403},
		{name: "records of a named domain", method: "POST", path: "/v2/domains/agents.example.com/records"},
		{name: "record update", method: "PUT", path: "/v2/domains/agents.example.com/records/5"},

		{name: "ssh key create read-only", method: "POST", path: "/v2/account/keys", want: 403},
		{name: "ssh key create", over: map[string]string{"ssh_keys": "{access: write}"}, method: "POST", path: "/v2/account/keys"},
		{name: "ssh key by id", method: "GET", path: "/v2/account/keys/123"},
		{name: "ssh key by fingerprint", method: "GET", path: "/v2/account/keys/aa:bb:cc"},
		{name: "ssh key delete read-only", method: "DELETE", path: "/v2/account/keys/123", want: 403},
		{name: "tag create", method: "POST", path: "/v2/tags"},
		{name: "tag create read-only", over: map[string]string{"tags": "{access: read}"}, method: "POST", path: "/v2/tags", want: 403},
		{name: "tag resources", method: "POST", path: "/v2/tags/web:1/resources"},
		{name: "tag read read-only", over: map[string]string{"tags": "{access: read}"}, method: "GET", path: "/v2/tags/web"},

		{name: "action", method: "GET", path: "/v2/actions/1"},
		{name: "account", method: "GET", path: "/v2/account"},
		{name: "image by slug", method: "GET", path: "/v2/images/ubuntu-24-04-x64"},
		{name: "droplet delete", method: "DELETE", path: "/v2/droplets/1"},
		{name: "firewall update", method: "PUT", path: "/v2/firewalls/" + uuid1},
		{name: "firewall rules", method: "POST", path: "/v2/firewalls/" + uuid1 + "/rules"},
		{name: "vpc members", method: "GET", path: "/v2/vpcs/" + uuid1 + "/members"},
		{name: "vpc patch", method: "PATCH", path: "/v2/vpcs/" + uuid1},
		{name: "volume delete", method: "DELETE", path: "/v2/volumes/" + uuid1},
	})
}

func TestPathForm(t *testing.T) {
	bad := []struct{ path, raw string }{
		{"/v2/droplets/../account", ""},
		{"/v2/droplets/1", "/v2/droplets%2F1"},
		{"/v2/../account", "/v2/%2e%2e/account"},
		{"/v2//droplets", ""},
		{"/v2/droplets", "/v2/%64roplets"},
		{"/v2/droplets/", ""},
		{"/v2/./droplets", ""},
		{"/v2/a%b", ""},
		{"", ""},
	}
	for _, c := range bad {
		if PathFormOK(c.path, c.raw) {
			t.Errorf("PathFormOK(%q, %q) = true, want false", c.path, c.raw)
		}
	}
	if !PathFormOK("/v2/droplets/1", "") {
		t.Error("a plain path was refused")
	}
}

func TestBudget(t *testing.T) {
	budget := map[string]string{
		"budget_monthly_usd": "40",
		"droplets":           "{regions: [nyc3], images: [ubuntu-24-04-x64], sizes: {small: {max: 10}, large: {max: 10}}}",
		"volumes":            "{regions: [nyc3], classes: [{max_size_gb: 200, max: 10}]}",
	}
	prices := map[string]float64{"small": 6, "large": 12}
	state := func(gbs []int, sizes ...string) *State {
		return &State{Droplets: dr(sizes...), Volumes: vols(gbs...), Prices: prices}
	}
	create := func(kv ...any) string { return dc(append([]any{"size", "large"}, kv...)...) }
	vresize := func(gb int) string {
		return obj(map[string]any{"type": "resize", "size_gigabytes": gb, "region": "nyc3"})
	}
	mixed := []string{"large", "large", "small"}
	run(t, with(stage1, budget), []tc{
		{name: "create within budget", method: "POST", path: "/v2/droplets", body: create(), st: state(nil, "large", "large")},
		{name: "create two over budget", method: "POST", path: "/v2/droplets", body: create("name", nil, "names", []string{"a", "b"}), st: state(nil, "large", "large"), want: 422, reason: "budget"},
		{name: "volume create to the budget", method: "POST", path: "/v2/volumes", body: vc("size_gigabytes", 40), st: state([]int{60}, mixed...)},
		{name: "volume create over budget", method: "POST", path: "/v2/volumes", body: vc("size_gigabytes", 50), st: state([]int{60}, mixed...), want: 422, reason: "budget"},
		{name: "resize over budget", method: "POST", path: "/v2/droplets/3/actions", body: `{"type":"resize","size":"large"}`, st: state([]int{60}, mixed...), want: 422, reason: "budget"},
		{name: "volume resize to the budget", method: "POST", path: "/v2/volumes/" + vid(1) + "/actions", body: vresize(100), st: state([]int{60}, mixed...)},
		{name: "volume resize over budget", method: "POST", path: "/v2/volumes/" + vid(1) + "/actions", body: vresize(110), st: state([]int{60}, mixed...), want: 422, reason: "budget"},
		{name: "downsize when over budget", method: "POST", path: "/v2/droplets/1/actions", body: `{"type":"resize","size":"small"}`, st: state(nil, "large", "large", "large", "large")},
		{name: "create when over budget", method: "POST", path: "/v2/droplets", body: create("size", "small"), st: state(nil, "large", "large", "large", "large"), want: 422, reason: "budget"},
		{name: "size without a price", method: "POST", path: "/v2/droplets", body: create(), st: &State{Prices: map[string]float64{"small": 6}}, want: 422, reason: "price list"},
		{name: "pending resize is priced at the larger size", method: "POST", path: "/v2/droplets", body: create("size", "small"),
			st:   &State{Droplets: []Droplet{{ID: "1", Sizes: []string{"small", "large"}, Region: "nyc3"}, {ID: "2", Sizes: []string{"large"}, Region: "nyc3"}, {ID: "3", Sizes: []string{"large"}, Region: "nyc3"}}, Prices: prices},
			want: 422, reason: "budget"},
	})
}
