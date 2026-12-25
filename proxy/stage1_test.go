package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const uuid1 = "11111111-1111-1111-1111-111111111111"

var ab = map[string]string{"droplets": sizes("{a: {max: 1}, b: {max: 1}}")}

// status sends a request and returns its status, or -1 on a client error. It
// is safe to call from several goroutines.
func (e *env) status(method, path, body string) int {
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(e.request(context.Background(), method, path, body))
	if err != nil {
		return -1
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func TestForwarding(t *testing.T) {
	e := newEnv(t, stage1)

	req := e.request(context.Background(), "POST", "/v2/droplets?x=1", `{"name":"a","size":"s-8vcpu-16gb","size":"s-1vcpu-1gb","region":"nyc3","image":"ubuntu-24-04-x64"}`)
	req.Header.Set("X-Forwarded-For", "10.0.0.1")
	req.Header.Set("X-HTTP-Method-Override", "DELETE")
	if resp := e.send(req); resp.Status != http.StatusAccepted {
		t.Fatalf("create: %d %s", resp.Status, resp.Body)
	}
	got := e.fake.seen("POST", "/v2/droplets")
	if len(got) != 1 {
		t.Fatalf("upstream saw %d creates", len(got))
	}
	r := got[0]
	if r.Header.Get("Authorization") != "Bearer "+realToken {
		t.Errorf("Authorization %q", r.Header.Get("Authorization"))
	}
	if want := strings.TrimPrefix(e.fake.srv.URL, "http://"); r.Host != want {
		t.Errorf("Host %q, want %q", r.Host, want)
	}
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-HTTP-Method-Override") != "" {
		t.Errorf("headers leaked: %v", r.Header)
	}
	if r.Length != int64(len(r.Body)) || len(r.TE) != 0 {
		t.Errorf("Content-Length %d for a body of %d, Transfer-Encoding %v", r.Length, len(r.Body), r.TE)
	}
	if r.Query != "" {
		t.Errorf("query %q reached upstream on a POST", r.Query)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal([]byte(r.Body), &body); err != nil {
		t.Fatal(err)
	}
	if strings.Count(r.Body, `"size"`) != 1 || string(body["size"]) != `"s-1vcpu-1gb"` {
		t.Errorf("size not forwarded once with the checked value: %s", r.Body)
	}
	if _, ok := body["with_droplet_agent"]; ok {
		t.Errorf("an absent field was added: %s", r.Body)
	}

	e.want(http.StatusOK, "GET", "/v2/volumes?name=x&region=nyc3", "")
	if got := e.fake.seen("GET", "/v2/volumes"); len(got) != 1 || got[0].Query != "name=x&region=nyc3" {
		t.Errorf("GET query not kept: %+v", got)
	}

	e.want(http.StatusNoContent, "DELETE", "/v2/droplets/1", "")
	e.want(http.StatusOK, "PUT", "/v2/firewalls/"+uuid1, `{"name":"f"}`)
	if len(e.fake.seen("DELETE", "/v2/droplets/1")) != 1 || len(e.fake.seen("PUT", "/v2/firewalls/"+uuid1)) != 1 {
		t.Error("DELETE or PUT did not reach upstream")
	}
}

func TestChunkedBody(t *testing.T) {
	e := newEnv(t, stage1)
	req := e.request(context.Background(), "POST", "/v2/droplets", "")
	req.Body = io.NopCloser(strings.NewReader(dropletJSON()))
	req.ContentLength = -1
	req.Header.Set("Content-Type", "application/json")
	if resp := e.send(req); resp.Status != http.StatusAccepted {
		t.Fatalf("create: %d %s", resp.Status, resp.Body)
	}
	got := e.fake.seen("POST", "/v2/droplets")[0]
	if got.Length != int64(len(got.Body)) || got.Length == 0 || len(got.TE) != 0 {
		t.Errorf("Content-Length %d, body %d, Transfer-Encoding %v", got.Length, len(got.Body), got.TE)
	}
}

func TestRejections(t *testing.T) {
	e := newEnv(t, stage1)

	req := e.request(context.Background(), "GET", "/v2/droplets", "")
	req.Header.Set("Authorization", "Bearer nope")
	if resp := e.send(req); resp.Status != http.StatusUnauthorized || resp.id() != "unauthorized" {
		t.Errorf("unknown key: %d %s", resp.Status, resp.Body)
	}
	req = e.request(context.Background(), "GET", "/v2/droplets", "")
	req.Header.Del("Authorization")
	if resp := e.send(req); resp.Status != http.StatusUnauthorized {
		t.Errorf("no key: %d", resp.Status)
	}

	big := `{"name":"` + strings.Repeat("a", MaxBody) + `"}`
	e.want(http.StatusRequestEntityTooLarge, "POST", "/v2/droplets", big)

	req = e.request(context.Background(), "POST", "/v2/droplets", dropletJSON())
	req.Header.Set("Content-Type", "text/plain")
	if resp := e.send(req); resp.Status != http.StatusUnprocessableEntity {
		t.Errorf("text/plain: %d", resp.Status)
	}

	resp := e.want(http.StatusForbidden, "GET", "/v2/apps", "")
	var body map[string]string
	if err := json.Unmarshal([]byte(resp.Body), &body); err != nil || body["id"] == "" || !strings.HasPrefix(body["message"], "digitalocean-proxy: ") {
		t.Errorf("blocked path body %q", resp.Body)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Errorf("blocked path content type %q", resp.Header.Get("Content-Type"))
	}

	e.want(http.StatusUnprocessableEntity, "POST", "/v2/droplets", dropletJSON("size", "s-8vcpu-16gb"))
	e.want(http.StatusUnprocessableEntity, "POST", "/v2/domains", `{"name":"agents.example.com","name":"evil.com"}`)
	e.want(http.StatusUnprocessableEntity, "POST", "/v2/droplets", dropletJSON("size", 5))
	e.want(http.StatusUnprocessableEntity, "POST", "/v2/droplets", dropletJSON("backups", "false"))
	e.want(http.StatusUnprocessableEntity, "POST", "/v2/volumes", `{"name":"v","region":"nyc3","size_gigabytes":"30"}`)
	e.want(http.StatusUnprocessableEntity, "POST", "/v2/volumes", `{"name":"v","region":"nyc3","size_gigabytes":30.5}`)

	for _, path := range []string{"/v2/droplets/../account", "/v2/droplets%2F1", "/v2/%2e%2e/account", "/v2//droplets", "/v2/%64roplets", "/v2/droplets/"} {
		conn, err := net.Dial("tcp", strings.TrimPrefix(e.srv.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = conn.Write([]byte("GET " + path + " HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer " + agentKey + "\r\nConnection: close\r\n\r\n"))
		raw, _ := io.ReadAll(conn)
		_ = conn.Close()
		if !strings.HasPrefix(string(raw), "HTTP/1.1 403") {
			t.Errorf("%s: %q", path, strings.SplitN(string(raw), "\r\n", 2)[0])
		}
	}

	if n := e.fake.total(); n != 0 {
		t.Errorf("upstream saw %d requests, want none", n)
	}
	for _, d := range e.decisions() {
		if d.Decision != decisionReject {
			t.Errorf("decision %+v", d)
		}
	}
}

func TestHealthz(t *testing.T) {
	e := newEnv(t, stage1)
	req := e.request(context.Background(), "GET", "/healthz", "")
	req.Header.Del("Authorization")
	if resp := e.send(req); resp.Status != http.StatusOK {
		t.Fatalf("healthz: %d", resp.Status)
	}
}

func TestLogsHoldNoSecrets(t *testing.T) {
	e := newEnv(t, stage1)
	e.want(http.StatusAccepted, "POST", "/v2/droplets", dropletJSON())
	e.want(http.StatusForbidden, "GET", "/v2/apps", "")
	e.want(http.StatusUnprocessableEntity, "POST", "/v2/droplets", dropletJSON("foo", 1))
	logs := e.logs.String()
	if strings.Contains(logs, agentKey) || strings.Contains(logs, realToken) {
		t.Errorf("a secret is in the logs: %s", logs)
	}
	all := e.decisions()
	if len(all) != 3 || all[0].Decision != decisionAllow || all[0].Status != http.StatusAccepted || all[0].Key != "agent-1" {
		t.Fatalf("decisions %+v", all)
	}
	if !strings.Contains(all[2].Reason, "foo") {
		t.Errorf("the unknown field is not named: %+v", all[2])
	}
}

func TestLookupFailures(t *testing.T) {
	budget := with(stage1, map[string]string{"budget_monthly_usd": "40"})
	cases := []struct {
		name     string
		sections map[string]string
		fail     string
		method   string
		path     string
		body     string
	}{
		{"firewall count", stage1, "/v2/firewalls", "POST", "/v2/firewalls", `{"name":"f"}`},
		{"droplet listing on create", stage1, "/v2/droplets", "POST", "/v2/droplets", dropletJSON()},
		{"droplet listing on resize", stage1, "/v2/droplets", "POST", dropletAction(1), resize(large)},
		{"droplet listing on rebuild", stage1, "/v2/droplets", "POST", dropletAction(1), `{"type":"rebuild","image":"ubuntu-24-04-x64"}`},
		{"volume listing on create", stage1, "/v2/volumes", "POST", "/v2/volumes", volumeJSON(30)},
		{"price list on a budgeted create", budget, "/v2/sizes", "POST", "/v2/droplets", dropletJSON()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, c.sections)
			e.fake.addDroplets(small)
			e.fake.respond("GET", c.fail, http.StatusInternalServerError)
			resp := e.want(http.StatusBadGateway, c.method, c.path, c.body)
			if resp.id() != "lookup_failed" {
				t.Errorf("body %s", resp.Body)
			}
			if w := e.fake.writes(); len(w) != 0 {
				t.Errorf("forwarded %+v", w)
			}
		})
	}

	t.Run("lookup timeout", func(t *testing.T) {
		e := newEnv(t, stage1)
		e.h.LookupTimeout = 50 * time.Millisecond
		e.fake.on("GET", "/v2/droplets", func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-e.fake.done:
			}
		})
		e.want(http.StatusBadGateway, "POST", "/v2/droplets", dropletJSON())
		e.fake.on("GET", "/v2/droplets", nil)
		e.want(http.StatusAccepted, "POST", "/v2/droplets", dropletJSON())
	})
}

func TestClientGoneDuringLookups(t *testing.T) {
	for _, audit := range []string{"false", "true"} {
		t.Run("audit "+audit, func(t *testing.T) {
			e := newEnv(t, with(stage1, map[string]string{"audit": audit}))
			arrived := make(chan struct{}, 1)
			e.fake.on("GET", "/v2/droplets", func(_ http.ResponseWriter, r *http.Request) {
				select {
				case arrived <- struct{}{}:
				default:
				}
				select {
				case <-r.Context().Done():
				case <-e.fake.done:
				}
			})
			ctx, cancel := context.WithCancel(context.Background())
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				resp, err := http.DefaultClient.Do(e.request(ctx, "POST", "/v2/droplets", dropletJSON()))
				if err == nil {
					_ = resp.Body.Close()
				}
			}()
			<-arrived
			cancel()
			<-finished
			eventually(t, "the decision line", func() bool { return len(e.decisions()) == 1 })
			if d := e.lastDecision(); d.Decision != decisionReject || d.Reason != "client_gone" || d.Status != 0 {
				t.Errorf("decision %+v", d)
			}
			if w := e.fake.writes(); len(w) != 0 {
				t.Errorf("forwarded %+v", w)
			}
			eventually(t, "the response status", func() bool {
				e.mu.Lock()
				defer e.mu.Unlock()
				return len(e.statuses) == 1
			})
			e.mu.Lock()
			status := e.statuses[0]
			e.mu.Unlock()
			if status != http.StatusBadGateway {
				t.Errorf("status %d, want 502", status)
			}

			e.fake.on("GET", "/v2/droplets", nil)
			e.want(http.StatusAccepted, "POST", "/v2/droplets", dropletJSON())
			if n := len(e.decisions()); n != 2 {
				t.Errorf("%d decision lines, want 2", n)
			}
		})
	}
}

// parallel sends the requests at once and returns how many got each status.
func (e *env) parallel(method string, paths []string, body string) map[int]int {
	var wg sync.WaitGroup
	var mu sync.Mutex
	got := map[int]int{}
	for _, path := range paths {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status := e.status(method, path, body)
			mu.Lock()
			got[status]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	return got
}

func TestParallelCreates(t *testing.T) {
	e := newEnv(t, with(stage1, map[string]string{"droplets": sizes("{s-1vcpu-1gb: {max: 3}}")}))
	paths := make([]string, 20)
	for i := range paths {
		paths[i] = "/v2/droplets"
	}
	got := e.parallel("POST", paths, dropletJSON())
	if got[http.StatusAccepted] != 3 || got[http.StatusUnprocessableEntity] != 17 {
		t.Errorf("statuses %v", got)
	}
	if n := len(e.fake.seen("POST", "/v2/droplets")); n != 3 {
		t.Errorf("%d creates forwarded, want 3", n)
	}
}

func TestParallelResizes(t *testing.T) {
	e := newEnv(t, with(stage1, map[string]string{"droplets": sizes("{s-1vcpu-1gb: {max: 20}, s-1vcpu-2gb: {max: 1}}")}))
	var paths []string
	for i := 1; i <= 20; i++ {
		e.fake.addDroplets(small)
		paths = append(paths, dropletAction(i))
	}
	got := e.parallel("POST", paths, resize(large))
	if got[http.StatusCreated] != 1 || got[http.StatusUnprocessableEntity] != 19 {
		t.Errorf("statuses %v", got)
	}
	if n := len(e.fake.writes()); n != 1 {
		t.Errorf("%d resizes forwarded, want 1", n)
	}
}

func TestParallelVolumeResizes(t *testing.T) {
	e := newEnv(t, with(stage1, map[string]string{"volumes": classes("[{max_size_gb: 50, max: 5}]", ", region_limits: {nyc3: {max_total_gb: 60}}")}))
	e.fake.addVolumes(20, 20)
	got := e.parallel("POST", []string{volumeAction(1), volumeAction(2)}, volumeResize(40))
	if got[http.StatusCreated] != 1 || got[http.StatusUnprocessableEntity] != 1 {
		t.Errorf("statuses %v", got)
	}
}

func TestPendingDropletResize(t *testing.T) {
	create := func(size string) string { return dropletJSON("size", size) }

	t.Run("holds both slots until listed", func(t *testing.T) {
		e := newEnv(t, with(stage1, ab))
		e.fake.addDroplets("a")
		e.want(http.StatusCreated, "POST", dropletAction(1), resize("b"))
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/droplets", create("a"))
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/droplets", create("b"))
		e.fake.setDropletSize(1, "b")
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/droplets", create("b"))
		e.want(http.StatusAccepted, "POST", "/v2/droplets", create("a"))
	})

	t.Run("resize back is allowed", func(t *testing.T) {
		e := newEnv(t, with(stage1, ab))
		e.fake.addDroplets("a")
		e.want(http.StatusCreated, "POST", dropletAction(1), resize("b"))
		e.want(http.StatusCreated, "POST", dropletAction(1), resize("a"))
	})

	t.Run("expires after the timeout", func(t *testing.T) {
		e := newEnv(t, with(stage1, ab), top("pending_timeout: 50ms"))
		e.fake.addDroplets("a")
		e.want(http.StatusCreated, "POST", dropletAction(1), resize("b"))
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/droplets", create("b"))
		e.clock.advance(50 * time.Millisecond)
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/droplets", create("a"))
		e.want(http.StatusAccepted, "POST", "/v2/droplets", create("b"))
	})

	t.Run("a replaced value holds its slot", func(t *testing.T) {
		e := newEnv(t, with(stage1, ab))
		e.fake.addDroplets("a")
		e.want(http.StatusCreated, "POST", dropletAction(1), resize("b"))
		e.want(http.StatusCreated, "POST", dropletAction(1), resize("a"))
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/droplets", create("b"))
		e.clock.advance(e.cfg.PendingTimeout)
		e.want(http.StatusAccepted, "POST", "/v2/droplets", create("b"))
	})

	t.Run("a 500 is recorded", func(t *testing.T) {
		e := newEnv(t, with(stage1, ab))
		e.fake.addDroplets("a")
		e.fake.respond("POST", dropletAction(1), http.StatusInternalServerError)
		e.want(http.StatusInternalServerError, "POST", dropletAction(1), resize("b"))
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/droplets", create("b"))
	})

	t.Run("a 422 is not recorded", func(t *testing.T) {
		e := newEnv(t, with(stage1, ab))
		e.fake.addDroplets("a")
		e.fake.respond("POST", dropletAction(1), http.StatusUnprocessableEntity)
		e.want(http.StatusUnprocessableEntity, "POST", dropletAction(1), resize("b"))
		e.want(http.StatusAccepted, "POST", "/v2/droplets", create("b"))
	})

	t.Run("rebuild is checked against both sizes", func(t *testing.T) {
		e := newEnv(t, with(stage1, map[string]string{"droplets": sizes("{a: {max: 1, images: [ubuntu-24-04-x64, debian-12-x64]}, b: {max: 1}}")}))
		e.fake.addDroplets("a")
		e.want(http.StatusCreated, "POST", dropletAction(1), resize("b"))
		e.want(http.StatusUnprocessableEntity, "POST", dropletAction(1), `{"type":"rebuild","image":"debian-12-x64"}`)
	})

	t.Run("dropped when the Droplet is gone", func(t *testing.T) {
		e := newEnv(t, with(stage1, map[string]string{"droplets": sizes("{s-1vcpu-1gb: {max: 1}, s-1vcpu-2gb: {max: 1}}")}))
		e.fake.addDroplets(small)
		e.want(http.StatusCreated, "POST", dropletAction(1), resize(large))
		e.fake.removeDroplet(1)
		e.want(http.StatusAccepted, "POST", "/v2/droplets", create(large))
	})

	t.Run("priced at the larger size", func(t *testing.T) {
		e := newEnv(t, with(stage1, map[string]string{"droplets": sizes("{a: {max: 5}, b: {max: 5}}"), "budget_monthly_usd": "17"}))
		e.fake.setPrices("a", 6, "b", 12)
		e.fake.addDroplets("a")
		e.want(http.StatusCreated, "POST", dropletAction(1), resize("b"))
		fetched := len(e.fake.seen("GET", "/v2/sizes"))
		resp := e.want(http.StatusUnprocessableEntity, "POST", "/v2/droplets", create("a"))
		if !strings.Contains(resp.Body, "budget") {
			t.Errorf("rejected for another reason: %s", resp.Body)
		}
		if n := len(e.fake.seen("GET", "/v2/sizes")); fetched == 0 || n != fetched {
			t.Errorf("%d price list requests after %d, want the list fetched once", n, fetched)
		}
	})
}

func TestPendingVolumeResize(t *testing.T) {
	two := "[{max_size_gb: 50, max: 1}, {max_size_gb: 100, max: 1}]"

	t.Run("holds both class slots until listed", func(t *testing.T) {
		e := newEnv(t, with(stage1, map[string]string{"volumes": classes(two, "")}))
		e.fake.addVolumes(20)
		e.want(http.StatusCreated, "POST", volumeAction(1), volumeResize(70))
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/volumes", volumeJSON(20))
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/volumes", volumeJSON(80))
		e.fake.setVolumeGB(1, 70)
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/volumes", volumeJSON(80))
		e.want(http.StatusCreated, "POST", "/v2/volumes", volumeJSON(20))
	})

	t.Run("two outstanding values", func(t *testing.T) {
		e := newEnv(t, with(stage1, map[string]string{"volumes": classes(two, ", region_limits: {nyc3: {max_total_gb: 100}}")}))
		e.fake.addVolumes(20)
		e.want(http.StatusCreated, "POST", volumeAction(1), volumeResize(70))
		e.want(http.StatusCreated, "POST", volumeAction(1), volumeResize(90))
		e.fake.setVolumeGB(1, 70)
		resp := e.want(http.StatusUnprocessableEntity, "POST", "/v2/volumes", volumeJSON(20))
		if !strings.Contains(resp.Body, "90 GB exist") {
			t.Errorf("rejected for another reason: %s", resp.Body)
		}
	})
}

func TestClientAbort(t *testing.T) {
	e := newEnv(t, with(stage1, map[string]string{"droplets": sizes("{a: {max: 20}, b: {max: 1}}")}))
	e.fake.addDroplets("a", "a")
	arrived := make(chan struct{})
	release := make(chan struct{})
	var cancelled atomic.Bool
	e.fake.on("POST", dropletAction(1), func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		select {
		case <-release:
		case <-r.Context().Done():
			cancelled.Store(true)
		}
		writeJSON(w, http.StatusCreated, map[string]any{"action": map[string]any{"id": 1}})
	})
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		resp, err := http.DefaultClient.Do(e.request(ctx, "POST", dropletAction(1), resize("b")))
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-arrived
	cancel()
	<-finished
	// Long enough for a proxy that followed the client's context to have
	// cancelled the upstream request.
	time.Sleep(100 * time.Millisecond)
	close(release)

	eventually(t, "the decision line", func() bool { return len(e.decisions()) == 1 })
	if cancelled.Load() {
		t.Error("the upstream request was cancelled with the client")
	}
	if got := e.fake.seen("POST", dropletAction(1)); len(got) != 1 || got[0].Body != `{"size":"b","type":"resize"}` {
		t.Errorf("upstream saw %+v", got)
	}
	if d := e.lastDecision(); d.Decision != decisionAllow || d.Status != http.StatusCreated || d.Path != dropletAction(1) {
		t.Errorf("decision %+v", d)
	}
	e.want(http.StatusUnprocessableEntity, "POST", dropletAction(2), resize("b"))
}

func drop(w http.ResponseWriter, _ *http.Request) {
	conn, _, err := w.(http.Hijacker).Hijack()
	if err == nil {
		_ = conn.Close()
	}
}

func TestUpstreamFailures(t *testing.T) {
	t.Run("dropped connection on a resize", func(t *testing.T) {
		e := newEnv(t, with(stage1, ab))
		e.fake.addDroplets("a")
		e.fake.on("POST", dropletAction(1), drop)
		resp := e.want(http.StatusBadGateway, "POST", dropletAction(1), resize("b"))
		if resp.id() != "upstream_error" {
			t.Errorf("body %s", resp.Body)
		}
		if d := e.lastDecision(); d.Decision != decisionAllow || d.Status != 0 {
			t.Errorf("decision %+v", d)
		}
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/droplets", dropletJSON("size", "b"))
	})

	t.Run("dropped connection on a GET", func(t *testing.T) {
		e := newEnv(t, stage1)
		e.fake.on("GET", "/v2/droplets", drop)
		resp := e.want(http.StatusBadGateway, "GET", "/v2/droplets", "")
		if resp.id() != "upstream_error" {
			t.Errorf("body %s", resp.Body)
		}
	})

	t.Run("no answer to a resize", func(t *testing.T) {
		e := newEnv(t, with(stage1, ab))
		e.h.ProxyTimeout = 50 * time.Millisecond
		e.fake.addDroplets("a")
		e.fake.on("POST", dropletAction(1), func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-e.fake.done:
			}
		})
		resp := e.want(http.StatusGatewayTimeout, "POST", dropletAction(1), resize("b"))
		if resp.id() != "upstream_timeout" {
			t.Errorf("body %s", resp.Body)
		}
		e.h.ProxyTimeout = DefaultProxyTimeout
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/droplets", dropletJSON("size", "b"))
	})
}

func TestPagination(t *testing.T) {
	many := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = small
		}
		return out
	}

	t.Run("droplets on a second page", func(t *testing.T) {
		e := newEnv(t, with(stage1, map[string]string{"droplets": sizes("{s-1vcpu-1gb: {max: 201}}")}))
		e.fake.addDroplets(many(201)...)
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/droplets", dropletJSON())
		if n := len(e.fake.seen("GET", "/v2/droplets")); n != 3 {
			t.Errorf("%d listing requests, want 3", n)
		}
	})

	t.Run("volumes on a second page", func(t *testing.T) {
		e := newEnv(t, with(stage1, map[string]string{"volumes": classes("[{max_size_gb: 50, max: 500}]", ", region_limits: {nyc3: {max_total_gb: 2010}}")}))
		for i := 0; i < 201; i++ {
			e.fake.addVolumes(10)
		}
		resp := e.want(http.StatusUnprocessableEntity, "POST", "/v2/volumes", volumeJSON(10))
		if !strings.Contains(resp.Body, "2010 GB exist") {
			t.Errorf("body %s", resp.Body)
		}
	})

	t.Run("a price on a second page", func(t *testing.T) {
		e := newEnv(t, with(stage1, map[string]string{"budget_monthly_usd": "100"}))
		var prices []any
		for i := 0; i < 200; i++ {
			prices = append(prices, "filler-"+string(rune('a'+i%26))+"-"+strings.Repeat("x", i/26+1), 1)
		}
		e.fake.setPrices(append(prices, small, 5)...)
		e.want(http.StatusAccepted, "POST", "/v2/droplets", dropletJSON())
	})

	t.Run("a lower page cap", func(t *testing.T) {
		e := newEnv(t, with(stage1, map[string]string{"droplets": sizes("{s-1vcpu-1gb: {max: 3}}")}))
		e.fake.pageCap = 2
		e.fake.addDroplets(many(3)...)
		e.want(http.StatusUnprocessableEntity, "POST", "/v2/droplets", dropletJSON())
	})

	t.Run("page ignored", func(t *testing.T) {
		e := newEnv(t, with(stage1, map[string]string{"droplets": sizes("{s-1vcpu-1gb: {max: 3}}")}))
		e.fake.ignorePage = true
		e.fake.pageCap = 2
		e.fake.addDroplets(many(2)...)
		e.want(http.StatusAccepted, "POST", "/v2/droplets", dropletJSON())
		if n := len(e.fake.seen("GET", "/v2/droplets")); n != 2 {
			t.Errorf("%d listing requests, want 2", n)
		}
	})

	t.Run("an item without an id", func(t *testing.T) {
		e := newEnv(t, stage1)
		e.fake.droplets = []fakeDroplet{{Size: small, Region: "nyc3", NoID: true}}
		e.want(http.StatusBadGateway, "POST", "/v2/droplets", dropletJSON())
	})

	t.Run("a listing that never ends", func(t *testing.T) {
		e := newEnv(t, stage1)
		e.fake.endless = true
		e.want(http.StatusBadGateway, "POST", "/v2/droplets", dropletJSON())
		if n := len(e.fake.seen("GET", "/v2/droplets")); n != 100 {
			t.Errorf("%d listing requests, want 100", n)
		}
	})
}

func TestAuditMode(t *testing.T) {
	audit := func(over map[string]string) map[string]string {
		return with(with(stage1, map[string]string{"audit": "true"}), over)
	}

	t.Run("would-be rejections are forwarded", func(t *testing.T) {
		e := newEnv(t, audit(nil))
		e.fake.addDroplets(small)
		badSize := dropletJSON("size", "s-8vcpu-16gb")
		unknown := `{"name":"a", "size":"s-1vcpu-1gb","region":"nyc3","image":"ubuntu-24-04-x64","foo":1}`

		e.want(http.StatusAccepted, "POST", "/v2/droplets?x=1", badSize)
		got := e.fake.seen("POST", "/v2/droplets")
		if len(got) != 1 || got[0].Body != badSize || got[0].Query != "x=1" || got[0].Header.Get("Authorization") != "Bearer "+realToken {
			t.Fatalf("upstream saw %+v", got)
		}
		if d := e.lastDecision(); d.Decision != decisionWouldReject || d.Status != http.StatusAccepted {
			t.Errorf("decision %+v", d)
		}

		e.want(http.StatusOK, "GET", "/v2/apps", "")
		if d := e.lastDecision(); d.Decision != decisionWouldReject || len(e.fake.seen("GET", "/v2/apps")) != 1 {
			t.Errorf("decision %+v", d)
		}

		e.want(http.StatusAccepted, "POST", "/v2/droplets", unknown)
		if got := e.fake.seen("POST", "/v2/droplets"); got[1].Body != unknown {
			t.Errorf("the original bytes were not forwarded: %s", got[1].Body)
		}
		if d := e.lastDecision(); d.Decision != decisionWouldReject || !strings.Contains(d.Reason, "foo") {
			t.Errorf("decision %+v", d)
		}

		e.fake.respond("GET", "/v2/firewalls", http.StatusInternalServerError)
		e.want(http.StatusCreated, "POST", "/v2/firewalls", `{"name":"f"}`)
		if d := e.lastDecision(); d.Decision != decisionWouldReject || d.Reason != "lookup_failed" {
			t.Errorf("decision %+v", d)
		}

		e.fake.respond("GET", "/v2/droplets", http.StatusInternalServerError)
		e.want(http.StatusCreated, "POST", dropletAction(1), `{"type":"rebuild","image":"ubuntu-24-04-x64"}`)
		if d := e.lastDecision(); d.Decision != decisionWouldReject || d.Reason != "lookup_failed" {
			t.Errorf("decision %+v", d)
		}
	})

	t.Run("checks before the policy still apply", func(t *testing.T) {
		e := newEnv(t, audit(nil))
		req := e.request(context.Background(), "GET", "/v2/droplets", "")
		req.Header.Set("Authorization", "Bearer nope")
		if resp := e.send(req); resp.Status != http.StatusUnauthorized {
			t.Errorf("unknown key: %d", resp.Status)
		}
		e.want(http.StatusForbidden, "GET", "/v2//droplets", "")
		e.want(http.StatusRequestEntityTooLarge, "POST", "/v2/droplets", `{"name":"`+strings.Repeat("a", MaxBody)+`"}`)
		if n := e.fake.total(); n != 0 {
			t.Errorf("upstream saw %d requests", n)
		}
	})

	t.Run("a static rejection is not recorded", func(t *testing.T) {
		e := newEnv(t, audit(ab))
		e.fake.addDroplets("a")
		e.want(http.StatusCreated, "POST", dropletAction(1), `{"type":"resize","size":"b","foo":1}`)
		if d := e.lastDecision(); d.Decision != decisionWouldReject {
			t.Errorf("decision %+v", d)
		}
		e.want(http.StatusAccepted, "POST", "/v2/droplets", dropletJSON("size", "b"))
		if d := e.lastDecision(); d.Decision != decisionAllow {
			t.Errorf("decision %+v", d)
		}
	})

	t.Run("a lookup rejection is recorded", func(t *testing.T) {
		e := newEnv(t, audit(map[string]string{"droplets": sizes("{a: {max: 1, images: [ubuntu-24-04-x64, debian-12-x64]}, b: {max: 1}}")}))
		e.fake.addDroplets("a", "b")
		e.want(http.StatusCreated, "POST", dropletAction(1), resize("b"))
		if d := e.lastDecision(); d.Decision != decisionWouldReject || !strings.Contains(d.Reason, `size "b"`) {
			t.Errorf("decision %+v", d)
		}
		e.want(http.StatusCreated, "POST", dropletAction(1), `{"type":"rebuild","image":"debian-12-x64"}`)
		if d := e.lastDecision(); d.Decision != decisionWouldReject {
			t.Errorf("decision %+v", d)
		}
	})
}
