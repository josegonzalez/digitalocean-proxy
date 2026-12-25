package proxy

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

const (
	uuid2  = "22222222-2222-2222-2222-222222222222"
	uuid3  = "33333333-3333-3333-3333-333333333333"
	dbSize = "db-s-1vcpu-1gb"
	node   = "s-2vcpu-4gb"
)

const snapshot = `{"type":"snapshot","name":"s"}`

func snapshots(maxDroplet int) map[string]string {
	return with(stage2, map[string]string{"snapshots": fmt.Sprintf("{max_droplet: %d, max_volume: 2}", maxDroplet)})
}

func TestSnapshotFloor(t *testing.T) {
	t.Run("counts snapshots the listing does not show yet", func(t *testing.T) {
		e := newEnv(t, snapshots(2))
		e.want(http.StatusCreated, "POST", dropletAction(1), snapshot)
		e.want(http.StatusCreated, "POST", dropletAction(1), snapshot)
		e.want(http.StatusUnprocessableEntity, "POST", dropletAction(1), snapshot)

		e.fake.setCount("snapshots:droplet", 2)
		e.want(http.StatusUnprocessableEntity, "POST", dropletAction(1), snapshot)

		e.want(http.StatusNoContent, "DELETE", "/v2/snapshots/123", "")
		e.fake.setCount("snapshots:droplet", 1)
		e.want(http.StatusCreated, "POST", dropletAction(1), snapshot)

		got := e.fake.seen("GET", "/v2/snapshots")
		if len(got) == 0 || !strings.Contains(got[0].Query, "resource_type=droplet") {
			t.Errorf("count lookup %+v", got)
		}
	})

	t.Run("expires after the timeout", func(t *testing.T) {
		e := newEnv(t, snapshots(2), top("pending_timeout: 50ms"))
		e.want(http.StatusCreated, "POST", dropletAction(1), snapshot)
		e.want(http.StatusCreated, "POST", dropletAction(1), snapshot)
		e.want(http.StatusUnprocessableEntity, "POST", dropletAction(1), snapshot)
		e.clock.advance(50 * time.Millisecond)
		e.want(http.StatusCreated, "POST", dropletAction(1), snapshot)
	})

	t.Run("a refused action does not raise it", func(t *testing.T) {
		e := newEnv(t, snapshots(1))
		e.fake.respond("POST", dropletAction(1), http.StatusUnprocessableEntity)
		e.want(http.StatusUnprocessableEntity, "POST", dropletAction(1), snapshot)
		e.fake.respond("POST", dropletAction(1), 0)
		e.want(http.StatusCreated, "POST", dropletAction(1), snapshot)
	})

	t.Run("only an accepted Droplet snapshot delete lowers it", func(t *testing.T) {
		e := newEnv(t, snapshots(2))
		e.want(http.StatusCreated, "POST", dropletAction(1), snapshot)
		e.want(http.StatusCreated, "POST", dropletAction(1), snapshot)
		e.fake.respond("DELETE", "/v2/snapshots/123", http.StatusNotFound)
		e.want(http.StatusNotFound, "DELETE", "/v2/snapshots/123", "")
		e.want(http.StatusNoContent, "DELETE", "/v2/snapshots/"+uuid1, "")
		e.want(http.StatusUnprocessableEntity, "POST", dropletAction(1), snapshot)
	})

	t.Run("volume snapshots", func(t *testing.T) {
		e := newEnv(t, snapshots(2))
		path := "/v2/volumes/" + uuid1 + "/snapshots"
		body := `{"volume_id":"` + uuid1 + `","name":"s"}`
		e.fake.setCount("snapshots:volume", 1)
		e.want(http.StatusCreated, "POST", path, body)
		e.fake.setCount("snapshots:volume", 2)
		e.want(http.StatusUnprocessableEntity, "POST", path, body)
		got := e.fake.seen("GET", "/v2/snapshots")
		if len(got) == 0 || !strings.Contains(got[0].Query, "resource_type=volume") {
			t.Errorf("count lookup %+v", got)
		}
	})

	t.Run("audit mode", func(t *testing.T) {
		e := newEnv(t, with(snapshots(1), map[string]string{"audit": "true"}))
		e.want(http.StatusCreated, "POST", dropletAction(1), snapshot)
		if d := e.lastDecision(); d.Decision != decisionAllow {
			t.Errorf("decision %+v", d)
		}
		e.want(http.StatusCreated, "POST", dropletAction(1), snapshot)
		if d := e.lastDecision(); d.Decision != decisionWouldReject {
			t.Errorf("decision %+v", d)
		}
	})

	t.Run("audit mode with a failed lookup", func(t *testing.T) {
		e := newEnv(t, with(snapshots(1), map[string]string{"audit": "true"}))
		e.fake.respond("GET", "/v2/snapshots", http.StatusInternalServerError)
		for i := 0; i < 2; i++ {
			e.want(http.StatusCreated, "POST", dropletAction(1), snapshot)
			if d := e.lastDecision(); d.Decision != decisionWouldReject || d.Reason != "lookup_failed" {
				t.Errorf("decision %+v", d)
			}
		}
		e.fake.respond("GET", "/v2/snapshots", 0)
		e.want(http.StatusCreated, "POST", dropletAction(1), snapshot)
		if d := e.lastDecision(); d.Decision != decisionWouldReject || !strings.Contains(d.Reason, "2 exist") {
			t.Errorf("decision %+v", d)
		}
	})
}

func (f *fake) addDatabase(id, engine, size, region string, nodes int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.databases = append(f.databases, map[string]any{"id": id, "engine": engine, "size": size, "region": region, "num_nodes": nodes})
}

func (f *fake) setDatabase(i int, field string, value any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.databases[i][field] = value
}

func (f *fake) clearDatabases() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.databases = nil
}

func databases(section string) map[string]string {
	return with(stage3, map[string]string{"databases": section})
}

func dbCreate(size string, nodes int) string {
	return fmt.Sprintf(`{"name":"d","engine":"pg","size":%q,"region":"nyc3","num_nodes":%d}`, size, nodes)
}

func dbResize(size string, nodes int) string {
	return fmt.Sprintf(`{"size":%q,"num_nodes":%d}`, size, nodes)
}

func dbPath(id, sub string) string {
	return "/v2/databases/" + id + sub
}

func TestDatabasePending(t *testing.T) {
	oneSize := func(limit int) string {
		return fmt.Sprintf("{engines: [pg], regions: [nyc3], sizes: {db-s-1vcpu-1gb: {max: %d}}}", limit)
	}
	twoRegions := "{engines: [pg], regions: [nyc3], sizes: {a: {max: 2, regions: [nyc3, sfo3]}, b: {max: 2}}}"

	t.Run("parallel resizes", func(t *testing.T) {
		e := newEnv(t, databases(oneSize(3)))
		e.fake.addDatabase(uuid1, "pg", dbSize, "nyc3", 1)
		e.fake.addDatabase(uuid2, "pg", dbSize, "nyc3", 1)
		got := e.parallel("PUT", []string{dbPath(uuid1, "/resize"), dbPath(uuid2, "/resize")}, dbResize(dbSize, 2))
		if got[http.StatusOK] != 1 || got[http.StatusUnprocessableEntity] != 1 {
			t.Errorf("statuses %v", got)
		}
	})

	t.Run("listing failure", func(t *testing.T) {
		e := newEnv(t, stage3)
		e.fake.respond("GET", "/v2/databases", http.StatusInternalServerError)
		e.want(http.StatusBadGateway, "POST", "/v2/databases", dbCreate(dbSize, 1))
		if w := e.fake.writes(); len(w) != 0 {
			t.Errorf("forwarded %+v", w)
		}
	})

	t.Run("resize holds the larger node count", func(t *testing.T) {
		e := newEnv(t, databases(oneSize(2)))
		e.fake.addDatabase(uuid1, "pg", dbSize, "nyc3", 1)
		e.want(http.StatusOK, "PUT", dbPath(uuid1, "/resize"), dbResize(dbSize, 2))
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/databases", dbCreate(dbSize, 1))
		e.fake.setDatabase(0, "num_nodes", 2)
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/databases", dbCreate(dbSize, 1))
	})

	t.Run("resize expires after the timeout", func(t *testing.T) {
		e := newEnv(t, databases(oneSize(2)), top("pending_timeout: 50ms"))
		e.fake.addDatabase(uuid1, "pg", dbSize, "nyc3", 1)
		e.want(http.StatusOK, "PUT", dbPath(uuid1, "/resize"), dbResize(dbSize, 2))
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/databases", dbCreate(dbSize, 1))
		e.clock.advance(50 * time.Millisecond)
		e.want(http.StatusCreated, "POST", "/v2/databases", dbCreate(dbSize, 1))
	})

	t.Run("migrate holds both regions", func(t *testing.T) {
		e := newEnv(t, databases(twoRegions))
		e.fake.addDatabase(uuid1, "pg", "a", "nyc3", 1)
		e.want(http.StatusOK, "PUT", dbPath(uuid1, "/migrate"), `{"region":"sfo3"}`)
		e.want(http.StatusUnprocessableEntity, "PUT", dbPath(uuid1, "/resize"), dbResize("b", 1))
		e.fake.setDatabase(0, "region", "sfo3")
		resp := e.want(http.StatusUnprocessableEntity, "PUT", dbPath(uuid1, "/resize"), dbResize("b", 1))
		if !strings.Contains(resp.Body, "region") {
			t.Errorf("rejected for another reason: %s", resp.Body)
		}
	})

	t.Run("migrate expires after the timeout", func(t *testing.T) {
		e := newEnv(t, databases(twoRegions), top("pending_timeout: 50ms"))
		e.fake.addDatabase(uuid1, "pg", "a", "nyc3", 1)
		e.want(http.StatusOK, "PUT", dbPath(uuid1, "/migrate"), `{"region":"sfo3"}`)
		e.want(http.StatusUnprocessableEntity, "PUT", dbPath(uuid1, "/resize"), dbResize("b", 1))
		e.clock.advance(50 * time.Millisecond)
		e.want(http.StatusOK, "PUT", dbPath(uuid1, "/resize"), dbResize("b", 1))
	})

	t.Run("a size change counts under both sizes", func(t *testing.T) {
		e := newEnv(t, databases("{engines: [pg], regions: [nyc3], sizes: {a: {max: 2}, b: {max: 2}}}"))
		e.fake.addDatabase(uuid1, "pg", "a", "nyc3", 1)
		e.want(http.StatusOK, "PUT", dbPath(uuid1, "/resize"), dbResize("b", 2))
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/databases", dbCreate("b", 1))
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/databases", dbCreate("a", 1))
		e.fake.clearDatabases()
		e.want(http.StatusCreated, "POST", "/v2/databases", dbCreate("b", 2))
	})

	t.Run("audit mode", func(t *testing.T) {
		e := newEnv(t, with(databases(oneSize(2)), map[string]string{"audit": "true"}))
		e.fake.addDatabase(uuid1, "pg", dbSize, "nyc3", 1)
		e.want(http.StatusOK, "PUT", dbPath(uuid1, "/resize"), dbResize(dbSize, 2))
		e.want(http.StatusCreated, "POST", "/v2/databases", dbCreate(dbSize, 1))
		if d := e.lastDecision(); d.Decision != decisionWouldReject || !strings.Contains(d.Reason, "nodes exist") {
			t.Errorf("decision %+v", d)
		}
	})

	t.Run("pagination", func(t *testing.T) {
		e := newEnv(t, databases(oneSize(201)))
		for i := 0; i < 201; i++ {
			e.fake.addDatabase(fmt.Sprintf("00000000-0000-0000-0000-%012d", i), "pg", dbSize, "nyc3", 1)
		}
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/databases", dbCreate(dbSize, 1))
	})

	t.Run("the autoscale object is re-encoded", func(t *testing.T) {
		e := newEnv(t, stage3)
		e.want(http.StatusCreated, "POST", "/v2/databases", `{"name":"d","engine":"pg","size":"db-s-1vcpu-1gb","region":"nyc3","num_nodes":1,"storage_autoscale":{"enabled":false,"enabled":false}}`)
		if got := e.fake.seen("POST", "/v2/databases")[0].Body; strings.Count(got, "enabled") != 1 {
			t.Errorf("upstream body %s", got)
		}
	})
}

type fakePool struct {
	ID        string
	Nodes     int
	AutoScale bool
	MaxNodes  int
	Droplets  []string
}

// setCluster replaces the fake's clusters with one cluster of the given pools.
func (f *fake) setCluster(pools ...fakePool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var list []any
	for _, p := range pools {
		var nodes []any
		for _, id := range p.Droplets {
			nodes = append(nodes, map[string]any{"id": id + "-node", "droplet_id": id})
		}
		list = append(list, map[string]any{
			"id": p.ID, "size": node, "count": p.Nodes, "auto_scale": p.AutoScale, "max_nodes": p.MaxNodes, "nodes": nodes,
		})
	}
	f.clusters = []map[string]any{{"id": uuid1, "node_pools": list}}
}

func kubernetes(limit int, over map[string]string) map[string]string {
	return with(with(stage4, map[string]string{"kubernetes": fmt.Sprintf("{max: 1, regions: [nyc3], node_sizes: {s-2vcpu-4gb: {max: %d}}}", limit)}), over)
}

func poolPath(pool string) string {
	return "/v2/kubernetes/clusters/" + uuid1 + "/node_pools/" + pool
}

const poolsPath = "/v2/kubernetes/clusters/" + uuid1 + "/node_pools"

func poolCreate(count int) string {
	return fmt.Sprintf(`{"name":"q","size":"s-2vcpu-4gb","count":%d}`, count)
}

func TestKubernetesPending(t *testing.T) {
	t.Run("parallel pool updates", func(t *testing.T) {
		e := newEnv(t, kubernetes(4, nil))
		e.fake.setCluster(fakePool{ID: uuid2, Nodes: 2}, fakePool{ID: uuid3, Nodes: 1})
		var wgot = map[int]int{}
		done := make(chan int, 2)
		go func() { done <- e.status("PUT", poolPath(uuid2), `{"count":3}`) }()
		go func() { done <- e.status("PUT", poolPath(uuid3), `{"count":2}`) }()
		wgot[<-done]++
		wgot[<-done]++
		if wgot[http.StatusOK] != 1 || wgot[http.StatusUnprocessableEntity] != 1 {
			t.Errorf("statuses %v", wgot)
		}
	})

	t.Run("listing failure", func(t *testing.T) {
		e := newEnv(t, stage4)
		e.fake.respond("GET", "/v2/kubernetes/clusters", http.StatusInternalServerError)
		e.want(http.StatusBadGateway, "POST", poolsPath, poolCreate(1))
	})

	t.Run("a replaced value still counts", func(t *testing.T) {
		e := newEnv(t, kubernetes(5, nil))
		e.fake.setCluster(fakePool{ID: uuid2, Nodes: 2})
		e.want(http.StatusOK, "PUT", poolPath(uuid2), `{"count":5}`)
		e.want(http.StatusOK, "PUT", poolPath(uuid2), `{"count":1}`)
		e.want(http.StatusUnprocessableEntity, "POST", poolsPath, poolCreate(1))
	})

	t.Run("a replaced value in audit mode", func(t *testing.T) {
		e := newEnv(t, kubernetes(5, map[string]string{"audit": "true"}))
		e.fake.setCluster(fakePool{ID: uuid2, Nodes: 2})
		e.want(http.StatusOK, "PUT", poolPath(uuid2), `{"count":5}`)
		e.want(http.StatusOK, "PUT", poolPath(uuid2), `{"count":1}`)
		e.want(http.StatusCreated, "POST", poolsPath, poolCreate(1))
		if d := e.lastDecision(); d.Decision != decisionWouldReject {
			t.Errorf("decision %+v", d)
		}
	})

	t.Run("a decrease frees nothing until listed", func(t *testing.T) {
		e := newEnv(t, kubernetes(3, nil))
		e.fake.setCluster(fakePool{ID: uuid2, Nodes: 3})
		e.want(http.StatusOK, "PUT", poolPath(uuid2), `{"count":1}`)
		e.want(http.StatusUnprocessableEntity, "POST", poolsPath, poolCreate(2))
		e.fake.setCluster(fakePool{ID: uuid2, Nodes: 1})
		e.want(http.StatusCreated, "POST", poolsPath, poolCreate(2))
	})

	t.Run("a decrease after the timeout", func(t *testing.T) {
		e := newEnv(t, kubernetes(3, nil), top("pending_timeout: 50ms"))
		e.fake.setCluster(fakePool{ID: uuid2, Nodes: 3})
		e.want(http.StatusOK, "PUT", poolPath(uuid2), `{"count":1}`)
		e.clock.advance(50 * time.Millisecond)
		e.want(http.StatusUnprocessableEntity, "POST", poolsPath, poolCreate(2))
	})

	t.Run("autoscaling turned on uses the listed limits", func(t *testing.T) {
		e := newEnv(t, kubernetes(5, nil))
		e.fake.setCluster(fakePool{ID: uuid2, Nodes: 2, MaxNodes: 4})
		e.want(http.StatusOK, "PUT", poolPath(uuid2), `{"auto_scale":true}`)
		e.want(http.StatusUnprocessableEntity, "POST", poolsPath, poolCreate(2))
		e.want(http.StatusCreated, "POST", poolsPath, poolCreate(1))
	})
}

func TestWorkerDroplets(t *testing.T) {
	setup := func(t *testing.T) *env {
		e := newEnv(t, with(stage4, map[string]string{"droplets": "{max: 2, regions: [nyc3], images: [ubuntu-24-04-x64], sizes: {s-1vcpu-1gb: {max: 2}, s-1vcpu-2gb: {max: 1}}}"}))
		e.fake.droplets = []fakeDroplet{{ID: 7, Size: node, Region: "nyc3"}, {ID: 8, Size: node, Region: "nyc3"}, {ID: 9, Size: small, Region: "nyc3"}}
		e.fake.setCluster(fakePool{ID: uuid2, Nodes: 2, Droplets: []string{"7", "8"}})
		return e
	}

	t.Run("workers are left out and protected", func(t *testing.T) {
		e := setup(t)
		e.want(http.StatusAccepted, "POST", "/v2/droplets", dropletJSON())
		e.want(http.StatusForbidden, "DELETE", "/v2/droplets/7", "")
		e.want(http.StatusForbidden, "POST", dropletAction(7), `{"type":"reboot"}`)
		e.want(http.StatusForbidden, "POST", dropletAction(7), resize(large))
		e.want(http.StatusCreated, "POST", dropletAction(9), `{"type":"reboot"}`)
		e.want(http.StatusCreated, "POST", dropletAction(9), resize(large))
		e.want(http.StatusNoContent, "DELETE", "/v2/droplets/9", "")
	})

	t.Run("cluster listing failure", func(t *testing.T) {
		e := setup(t)
		e.fake.respond("GET", "/v2/kubernetes/clusters", http.StatusInternalServerError)
		for _, id := range []int{7, 9} {
			e.want(http.StatusBadGateway, "POST", dropletAction(id), `{"type":"reboot"}`)
			e.want(http.StatusBadGateway, "POST", dropletAction(id), resize(large))
			e.want(http.StatusBadGateway, "DELETE", fmt.Sprintf("/v2/droplets/%d", id), "")
		}
		if w := e.fake.writes(); len(w) != 0 {
			t.Errorf("forwarded %+v", w)
		}
	})
}
