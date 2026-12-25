package policy

import (
	"testing"
)

const (
	uuid2  = "22222222-2222-2222-2222-222222222222"
	dbSize = "db-s-1vcpu-1gb"
	node   = "s-2vcpu-4gb"
)

func TestLoadBalancers(t *testing.T) {
	base := map[string]any{"name": "l", "region": "nyc3", "size_unit": 2}
	lb := func(kv ...any) string { return obj(base, kv...) }
	global := map[string]string{"load_balancers": "{max: 1, max_size_unit: 2, regions: [nyc3], types: [GLOBAL]}"}
	item := "/v2/load_balancers/" + uuid1
	run(t, stage2, []tc{
		{name: "create", method: "POST", path: "/v2/load_balancers", body: lb()},
		{name: "create at the limit", method: "POST", path: "/v2/load_balancers", body: lb(), st: counts(CountLoadBalancers, 1), want: 422},
		{name: "size unit over", method: "POST", path: "/v2/load_balancers", body: lb("size_unit", 3), want: 422},
		{name: "lb-small", method: "POST", path: "/v2/load_balancers", body: lb("size_unit", nil, "size", "lb-small")},
		{name: "lb-medium", method: "POST", path: "/v2/load_balancers", body: lb("size_unit", nil, "size", "lb-medium"), want: 422},
		{name: "no size", method: "POST", path: "/v2/load_balancers", body: lb("size_unit", nil)},
		{name: "size and size_unit", method: "POST", path: "/v2/load_balancers", body: lb("size", "lb-small"), want: 422},
		{name: "unknown size", method: "POST", path: "/v2/load_balancers", body: lb("size_unit", nil, "size", "lb-huge"), want: 422},
		{name: "size unit zero", method: "POST", path: "/v2/load_balancers", body: lb("size_unit", 0), want: 422},
		{name: "size unit as a string", method: "POST", path: "/v2/load_balancers", body: lb("size_unit", "2"), want: 422},
		{name: "region not listed", method: "POST", path: "/v2/load_balancers", body: lb("region", "sfo3"), want: 422},
		{name: "global not listed", method: "POST", path: "/v2/load_balancers", body: lb("region", nil, "type", "GLOBAL"), want: 422},
		{name: "global without a region", over: global, method: "POST", path: "/v2/load_balancers", body: lb("region", nil, "type", "GLOBAL")},
		{name: "regional without a region", method: "POST", path: "/v2/load_balancers", body: lb("region", nil, "type", "REGIONAL"), want: 422},
		{name: "update over the size", method: "PUT", path: item, body: lb("size_unit", 3), want: 422},
		{name: "update is not counted", method: "PUT", path: item, body: lb(), st: counts(CountLoadBalancers, 1)},
		{name: "unknown field", method: "POST", path: "/v2/load_balancers", body: lb("foo", 1), want: 422, reason: "foo"},
		{name: "droplets sub-route", method: "POST", path: item + "/droplets", want: 403},
		{name: "forwarding rules sub-route", method: "POST", path: item + "/forwarding_rules", want: 403},
		{name: "certificates read", method: "GET", path: "/v2/certificates"},
		{name: "certificate read", method: "GET", path: "/v2/certificates/" + uuid1},
		{name: "certificate create", method: "POST", path: "/v2/certificates", want: 403},
		{name: "certificates without the section", over: map[string]string{"load_balancers": "-"}, method: "GET", path: "/v2/certificates", want: 403},
		{name: "delete", method: "DELETE", path: item},
	})
}

func TestProjects(t *testing.T) {
	item := "/v2/projects/" + uuid1
	run(t, stage2, []tc{
		{name: "create", method: "POST", path: "/v2/projects", body: `{}`, st: counts(CountProjects, 1)},
		{name: "create at the limit", method: "POST", path: "/v2/projects", body: `{}`, st: counts(CountProjects, 2), want: 422},
		{name: "default", method: "GET", path: "/v2/projects/default"},
		{name: "patch", method: "PATCH", path: item},
		{name: "assign resources", method: "POST", path: item + "/resources"},
		{name: "delete", method: "DELETE", path: item},
		{name: "without the section", over: map[string]string{"projects": "-"}, method: "GET", path: "/v2/projects", want: 403},
	})
}

func TestSnapshots(t *testing.T) {
	action := "/v2/droplets/1/actions"
	vsnap := "/v2/volumes/" + uuid1 + "/snapshots"
	vbody := `{"volume_id":"` + uuid1 + `","name":"s","description":"","tags":[]}`
	run(t, stage2, []tc{
		{name: "droplet snapshot", method: "POST", path: action, body: `{"type":"snapshot","name":"s"}`, st: counts(CountDropletSnapshots, 1)},
		{name: "droplet snapshot at the limit", method: "POST", path: action, body: `{"type":"snapshot","name":"s"}`, st: counts(CountDropletSnapshots, 2), want: 422},
		{name: "droplet snapshot unknown field", method: "POST", path: action, body: `{"type":"snapshot","name":"s","foo":1}`, want: 422, reason: "foo"},
		{name: "volume snapshot", method: "POST", path: vsnap, body: vbody, st: counts(CountVolumeSnapshots, 1)},
		{name: "volume snapshot at the limit", method: "POST", path: vsnap, body: vbody, st: counts(CountVolumeSnapshots, 2), want: 422},
		{name: "read by number", method: "GET", path: "/v2/snapshots/123"},
		{name: "read by uuid", method: "GET", path: "/v2/snapshots/" + uuid1},
		{name: "list for a droplet", method: "GET", path: "/v2/droplets/1/snapshots"},
		{name: "list for a volume", method: "GET", path: vsnap},
		{name: "delete", method: "DELETE", path: "/v2/snapshots/123"},
		{name: "volume from a snapshot", method: "POST", path: "/v2/volumes", body: vc("snapshot_id", "x"), want: 422},
		{name: "snapshots list without the section", over: map[string]string{"snapshots": "-"}, method: "GET", path: "/v2/snapshots", want: 403},
	})
}

func TestSnapshotDeleteEffect(t *testing.T) {
	cfg, key := load(t, stage2)
	for path, want := range map[string]bool{"/v2/snapshots/123": true, "/v2/snapshots/" + uuid1: false} {
		req, rej := Prepare(cfg, key, "DELETE", path, "", nil)
		if rej != nil {
			t.Fatal(rej.Reason)
		}
		if got := req.Effect(nil) != nil; got != want {
			t.Errorf("%s: effect %v, want %v", path, got, want)
		}
	}
}

// dbs builds 1-size pg clusters in nyc3 with the given node counts.
func dbs(nodes ...int) *State {
	st := &State{}
	for i, n := range nodes {
		st.Databases = append(st.Databases, Database{ID: []string{uuid1, uuid2}[i], Engine: "pg", Sizes: []string{dbSize}, Regions: []string{"nyc3"}, Nodes: n})
	}
	return st
}

var dbBody = map[string]any{
	"name": "d", "engine": "pg", "version": "17", "size": dbSize, "region": "nyc3", "num_nodes": 1,
	"private_network_uuid": "", "project_id": "", "rules": nil,
}

func db(kv ...any) string { return obj(dbBody, kv...) }

func TestDatabases(t *testing.T) {
	noMax := map[string]string{"databases": "{engines: [pg], regions: [nyc3], max_storage_mib: 61440, sizes: {db-s-1vcpu-1gb: {max: 2}}}"}
	noStorage := map[string]string{"databases": "{max: 1, engines: [pg], regions: [nyc3], sizes: {db-s-1vcpu-1gb: {max: 2}}}"}
	perSize := map[string]string{"databases": "{engines: [pg], regions: [nyc3], sizes: {a: {max: 2, engines: [pg, mysql], regions: [nyc3, sfo3]}, b: {max: 2}}}"}
	one := func(engine, region, size string) *State {
		return &State{Databases: []Database{{ID: uuid1, Engine: engine, Sizes: []string{size}, Regions: []string{region}, Nodes: 1}}}
	}
	item := "/v2/databases/" + uuid1
	resize := func(kv ...any) string { return obj(map[string]any{"size": dbSize, "num_nodes": 2}, kv...) }
	withNull := `{"name":"d","engine":"pg","version":"17","size":"db-s-1vcpu-1gb","region":"nyc3","num_nodes":1,"private_network_uuid":"","project_id":"","rules":null}`
	run(t, stage3, []tc{
		{name: "create", method: "POST", path: "/v2/databases", body: withNull},
		{name: "create too many nodes", method: "POST", path: "/v2/databases", body: db("num_nodes", 3), want: 422},
		{name: "create at the cluster cap", method: "POST", path: "/v2/databases", body: db(), st: dbs(1), want: 422, reason: "clusters"},
		{name: "no cluster cap", over: noMax, method: "POST", path: "/v2/databases", body: db(), st: dbs(1)},
		{name: "no cluster cap, node limit", over: noMax, method: "POST", path: "/v2/databases", body: db("num_nodes", 2), st: dbs(1), want: 422, reason: "nodes"},
		{name: "engine", method: "POST", path: "/v2/databases", body: db("engine", "mysql"), want: 422},
		{name: "region", method: "POST", path: "/v2/databases", body: db("region", "sfo3"), want: 422},
		{name: "size", method: "POST", path: "/v2/databases", body: db("size", "db-s-2vcpu-4gb"), want: 422},
		{name: "zero nodes", method: "POST", path: "/v2/databases", body: db("num_nodes", 0), want: 422},
		{name: "nodes as a string", method: "POST", path: "/v2/databases", body: db("num_nodes", "1"), want: 422},
		{name: "storage at the limit", method: "POST", path: "/v2/databases", body: db("storage_size_mib", 61440)},
		{name: "storage over the limit", method: "POST", path: "/v2/databases", body: db("storage_size_mib", 61441), want: 422},
		{name: "storage with no limit set", over: noStorage, method: "POST", path: "/v2/databases", body: db("storage_size_mib", 10240), want: 422},
		{name: "autoscale on", method: "POST", path: "/v2/databases", body: db("storage_autoscale", map[string]any{"enabled": true}), want: 422},
		{name: "autoscale off", method: "POST", path: "/v2/databases", body: db("storage_autoscale", map[string]any{"enabled": false})},
		{name: "autoscale as a string", method: "POST", path: "/v2/databases", body: db("storage_autoscale", map[string]any{"enabled": "false"}), want: 422},
		{name: "autoscale duplicate key", method: "POST", path: "/v2/databases",
			body: `{"name":"d","engine":"pg","size":"db-s-1vcpu-1gb","region":"nyc3","num_nodes":1,"storage_autoscale":{"enabled":false,"enabled":true}}`, want: 422},
		{name: "autoscale wrong case", method: "POST", path: "/v2/databases",
			body: `{"name":"d","engine":"pg","size":"db-s-1vcpu-1gb","region":"nyc3","num_nodes":1,"storage_autoscale":{"Enabled":true}}`, want: 422},
		{name: "backup restore", method: "POST", path: "/v2/databases", body: db("backup_restore", map[string]any{"database_name": "x"}), want: 422},
		{name: "unknown field", method: "POST", path: "/v2/databases", body: db("foo", 1), want: 422, reason: "foo"},

		{name: "resize", method: "PUT", path: item + "/resize", body: resize(), st: dbs(1)},
		{name: "resize too many nodes", method: "PUT", path: item + "/resize", body: resize("num_nodes", 3), st: dbs(1), want: 422},
		{name: "resize to an unlisted size", method: "PUT", path: item + "/resize", body: resize("size", "db-s-2vcpu-4gb"), st: dbs(1), want: 422},
		{name: "resize without nodes", method: "PUT", path: item + "/resize", body: resize("num_nodes", nil), st: dbs(1), want: 422},
		{name: "resize without a size", method: "PUT", path: item + "/resize", body: resize("size", nil), st: dbs(1), want: 422},
		{name: "resize nodes as a string", method: "PUT", path: item + "/resize", body: resize("num_nodes", "2"), st: dbs(1), want: 422},
		{name: "resize storage over", method: "PUT", path: item + "/resize", body: resize("storage_size_mib", 61441), st: dbs(1), want: 422},
		{name: "resize of an unknown cluster", method: "PUT", path: "/v2/databases/" + uuid2 + "/resize", body: resize(), st: dbs(1), want: 422},

		{name: "per size: resize a mysql cluster", over: perSize, method: "PUT", path: item + "/resize", body: resize("size", "b", "num_nodes", 1), st: one("mysql", "nyc3", "a"), want: 422},
		{name: "per size: resize a cluster in sfo3", over: perSize, method: "PUT", path: item + "/resize", body: resize("size", "b", "num_nodes", 1), st: one("pg", "sfo3", "a"), want: 422},
		{name: "per size: resize", over: perSize, method: "PUT", path: item + "/resize", body: resize("size", "b", "num_nodes", 1), st: one("pg", "nyc3", "a")},
		{name: "per size: migrate", over: perSize, method: "PUT", path: item + "/migrate", body: `{"region":"sfo3","private_network_uuid":""}`, st: one("pg", "nyc3", "a")},
		{name: "per size: migrate on the default list", over: perSize, method: "PUT", path: item + "/migrate", body: `{"region":"sfo3"}`, st: one("pg", "nyc3", "b"), want: 422},

		{name: "autoscale route on", method: "PUT", path: item + "/autoscale", body: `{"storage":{"enabled":true}}`, want: 422},
		{name: "autoscale route off", method: "PUT", path: item + "/autoscale", body: `{"storage":{"enabled":false}}`},
		{name: "autoscale route duplicate key", method: "PUT", path: item + "/autoscale", body: `{"storage":{"enabled":false,"enabled":true}}`, want: 422},
		{name: "autoscale route wrong case", method: "PUT", path: item + "/autoscale", body: `{"storage":{"Enabled":true}}`, want: 422},
		{name: "autoscale route empty", method: "PUT", path: item + "/autoscale", body: `{"storage":{}}`, want: 422},
		{name: "autoscale route unknown key", method: "PUT", path: item + "/autoscale", body: `{"storage":{"enabled":false,"foo":1}}`, want: 422},

		{name: "create a database", method: "POST", path: item + "/dbs"},
		{name: "firewall", method: "PUT", path: item + "/firewall"},
		{name: "config", method: "PATCH", path: item + "/config"},
		{name: "reset auth", method: "POST", path: item + "/users/u/reset_auth"},
		{name: "user", method: "GET", path: item + "/users/app.user_1"},
		{name: "delete", method: "DELETE", path: item},
		{name: "options", method: "GET", path: "/v2/databases/options"},
		{name: "replica create", method: "POST", path: item + "/replicas", want: 403},
		{name: "replica list", method: "GET", path: item + "/replicas", want: 403},
		{name: "log sink", method: "POST", path: item + "/logsink", want: 403},
		{name: "online migration", method: "PUT", path: item + "/online-migration", want: 403},
		{name: "vector databases", method: "GET", path: "/v2/vector-databases", want: 403},
	})
}

func TestAutoscaleIsReencoded(t *testing.T) {
	cfg, key := load(t, stage3)
	body := `{"name":"d","engine":"pg","size":"db-s-1vcpu-1gb","region":"nyc3","num_nodes":1,"storage_autoscale":{"enabled":false, "enabled":false}}`
	req, rej := Prepare(cfg, key, "POST", "/v2/databases", "application/json", []byte(body))
	if rej != nil {
		t.Fatal(rej.Reason)
	}
	if got := string(req.Body["storage_autoscale"]); got != `{"enabled":false}` {
		t.Errorf("storage_autoscale forwarded as %s", got)
	}
}

// cluster builds one cluster with the given pools.
func cluster(pools ...Pool) *State {
	return &State{Clusters: []Cluster{{ID: uuid1, Pools: pools}}}
}

func pool(id string, nodes int) Pool {
	return Pool{ID: id, Size: node, Nodes: nodes, Count: nodes}
}

func TestKubernetes(t *testing.T) {
	create := func(poolKV []any, kv ...any) string {
		p := map[string]any{"name": "p", "size": node, "count": 2}
		for i := 0; i+1 < len(poolKV); i += 2 {
			if poolKV[i+1] == nil {
				delete(p, poolKV[i].(string))
				continue
			}
			p[poolKV[i].(string)] = poolKV[i+1]
		}
		return obj(map[string]any{
			"name": "k", "region": "nyc3", "version": "1.33", "ha": false, "node_pools": []any{p},
			"maintenance_policy": nil, "auto_upgrade": false, "surge_upgrade": false,
		}, kv...)
	}
	haOK := map[string]string{"kubernetes": "{max: 1, regions: [nyc3], ha: true, node_sizes: {s-2vcpu-4gb: {max: 3}}}"}
	clusters := "/v2/kubernetes/clusters"
	item := clusters + "/" + uuid1
	pools := item + "/node_pools"
	p1 := pools + "/" + uuid2
	two := cluster(pool(uuid2, 2))
	scaling := cluster(Pool{ID: uuid2, Size: node, Nodes: 3, Count: 1, AutoScale: true, MaxNodes: 3})
	run(t, stage4, []tc{
		{name: "create", method: "POST", path: clusters, body: create(nil)},
		{name: "create at the limit", method: "POST", path: clusters, body: create(nil), st: cluster(), want: 422, reason: "clusters"},
		{name: "too many nodes", method: "POST", path: clusters, body: create([]any{"count", 4}), want: 422},
		{name: "autoscale over", method: "POST", path: clusters, body: create([]any{"auto_scale", true, "min_nodes", 1, "max_nodes", 4, "count", 1}), want: 422},
		{name: "autoscale within", method: "POST", path: clusters, body: create([]any{"auto_scale", true, "min_nodes", 1, "max_nodes", 3, "count", 1})},
		{name: "autoscale count over", method: "POST", path: clusters, body: create([]any{"auto_scale", true, "max_nodes", 3, "count", 10}), want: 422},
		{name: "autoscale min over", method: "POST", path: clusters, body: create([]any{"auto_scale", true, "min_nodes", 5, "max_nodes", 3, "count", 1}), want: 422},
		{name: "zero count", method: "POST", path: clusters, body: create([]any{"count", 0}), want: 422},
		{name: "count as a string", method: "POST", path: clusters, body: create([]any{"count", "2"}), want: 422},
		{name: "autoscale as a string", method: "POST", path: clusters, body: create([]any{"auto_scale", "true"}), want: 422},
		{name: "pool duplicate key", method: "POST", path: clusters,
			body: `{"name":"k","region":"nyc3","ha":false,"node_pools":[{"name":"p","size":"s-2vcpu-4gb","count":1,"count":9}]}`, want: 422},
		{name: "pool wrong case", method: "POST", path: clusters,
			body: `{"name":"k","region":"nyc3","ha":false,"node_pools":[{"name":"p","size":"s-2vcpu-4gb","Count":9}]}`, want: 422},
		{name: "pool size", method: "POST", path: clusters, body: create([]any{"size", huge}), want: 422},
		{name: "region", method: "POST", path: clusters, body: create(nil, "region", "sfo3"), want: 422},
		{name: "ha on", method: "POST", path: clusters, body: create(nil, "ha", true), want: 422},
		{name: "ha on when allowed", over: haOK, method: "POST", path: clusters, body: create(nil, "ha", true)},
		{name: "ha absent", method: "POST", path: clusters, body: create(nil, "ha", nil), want: 422},
		{name: "ha absent when allowed", over: haOK, method: "POST", path: clusters, body: create(nil, "ha", nil)},
		{name: "ha as a string", method: "POST", path: clusters, body: create(nil, "ha", "false"), want: 422},
		{name: "no pools", method: "POST", path: clusters, body: create(nil, "node_pools", []any{}), want: 422},
		{name: "unknown field", method: "POST", path: clusters, body: create(nil, "foo", 1), want: 422, reason: "foo"},

		{name: "pool create", method: "POST", path: pools, body: `{"name":"q","size":"s-2vcpu-4gb","count":1}`, st: two},
		{name: "pool create over", method: "POST", path: pools, body: `{"name":"q","size":"s-2vcpu-4gb","count":2}`, st: two, want: 422},
		{name: "pool create beside an autoscaling pool", method: "POST", path: pools, body: `{"name":"q","size":"s-2vcpu-4gb","count":1}`,
			st: cluster(Pool{ID: uuid2, Size: node, Nodes: 2, Count: 1, AutoScale: true, MaxNodes: 2})},
		{name: "pool create over beside an autoscaling pool", method: "POST", path: pools, body: `{"name":"q","size":"s-2vcpu-4gb","count":2}`,
			st: cluster(Pool{ID: uuid2, Size: node, Nodes: 2, Count: 1, AutoScale: true, MaxNodes: 2}), want: 422},

		{name: "pool update", method: "PUT", path: p1, body: `{"count":3}`, st: two},
		{name: "pool update over", method: "PUT", path: p1, body: `{"count":4}`, st: two, want: 422},
		{name: "pool update autoscale over", method: "PUT", path: p1, body: `{"auto_scale":true,"max_nodes":4}`, st: two, want: 422},
		{name: "pool update autoscale within", method: "PUT", path: p1, body: `{"auto_scale":true,"max_nodes":3}`, st: two},
		{name: "pool update autoscale alone", method: "PUT", path: p1, body: `{"auto_scale":true}`, st: two},
		{name: "pool update to zero", method: "PUT", path: p1, body: `{"count":0}`, st: two, want: 422},
		{name: "pool rename", method: "PUT", path: p1, body: `{"name":"r"}`, st: two},
		{name: "pool autoscale off", method: "PUT", path: p1, body: `{"auto_scale":false,"count":2}`, st: scaling},
		{name: "pool update of an unknown pool", method: "PUT", path: pools + "/" + uuid1, body: `{"count":1}`, st: two, want: 422},

		{name: "cluster ha on", method: "PUT", path: item, body: `{"ha":true}`, want: 422},
		{name: "cluster rename", method: "PUT", path: item, body: `{"name":"x"}`},
		{name: "upgrade", method: "POST", path: item + "/upgrade"},
		{name: "delete", method: "DELETE", path: item},
		{name: "pool delete", method: "DELETE", path: p1},
		{name: "dangerous destroy", method: "DELETE", path: item + "/destroy_with_associated_resources/dangerous"},
		{name: "credentials", method: "GET", path: item + "/credentials"},
		{name: "options", method: "GET", path: "/v2/kubernetes/options"},
		{name: "registry", method: "POST", path: "/v2/kubernetes/registry", want: 403},
		{name: "recycle", method: "POST", path: p1 + "/recycle", want: 403},
		{name: "node delete", method: "DELETE", path: p1 + "/nodes/" + uuid1, want: 403},
		{name: "selective destroy", method: "DELETE", path: item + "/destroy_with_associated_resources/selective", want: 403},
	})
}

func TestWorkerDroplets(t *testing.T) {
	capped := map[string]string{"droplets": dpol("max: 2, ")}
	st := func() *State {
		return &State{
			Droplets: []Droplet{
				{ID: "7", Sizes: []string{node}, Region: "nyc3"},
				{ID: "8", Sizes: []string{node}, Region: "nyc3"},
				{ID: "9", Sizes: []string{small}, Region: "nyc3"},
			},
			Clusters: []Cluster{{ID: uuid1, Pools: []Pool{{ID: uuid2, Size: node, Nodes: 2, Count: 2, DropletIDs: []string{"7", "8"}}}}},
		}
	}
	resizeLarge := `{"type":"resize","size":"s-1vcpu-2gb"}`
	run(t, stage4, []tc{
		{name: "workers are not counted", over: capped, method: "POST", path: "/v2/droplets", body: dc(), st: st()},
		{name: "workers count without the section", over: map[string]string{"droplets": dpol("max: 2, "), "kubernetes": "-"}, method: "POST", path: "/v2/droplets", body: dc(), st: st(), want: 422},
		{name: "delete a worker", method: "DELETE", path: "/v2/droplets/7", st: st(), want: 403},
		{name: "reboot a worker", method: "POST", path: "/v2/droplets/7/actions", body: `{"type":"reboot"}`, st: st(), want: 403},
		{name: "resize a worker", method: "POST", path: "/v2/droplets/7/actions", body: resizeLarge, st: st(), want: 403},
		{name: "reboot a Droplet", method: "POST", path: "/v2/droplets/9/actions", body: `{"type":"reboot"}`, st: st()},
		{name: "resize a Droplet", method: "POST", path: "/v2/droplets/9/actions", body: resizeLarge, st: st()},
		{name: "delete a Droplet", method: "DELETE", path: "/v2/droplets/9", st: st()},
	})
}

func TestKubernetesBudget(t *testing.T) {
	budget := map[string]string{
		"budget_monthly_usd": "100",
		"kubernetes":         "{max: 1, regions: [nyc3], node_sizes: {s-2vcpu-4gb: {max: 10}}}",
	}
	prices := map[string]float64{node: 24}
	create := `{"name":"k","region":"nyc3","ha":false,"node_pools":[{"name":"p","size":"s-2vcpu-4gb","count":3}]}`
	existing := cluster(pool(uuid2, 3))
	existing.Prices = prices
	run(t, with(stage4, budget), []tc{
		{name: "cluster within budget", method: "POST", path: "/v2/kubernetes/clusters", body: create, st: &State{Prices: prices}},
		{name: "pool update over budget", method: "PUT", path: "/v2/kubernetes/clusters/" + uuid1 + "/node_pools/" + uuid2, body: `{"count":5}`, st: existing, want: 422, reason: "budget"},
	})
}
