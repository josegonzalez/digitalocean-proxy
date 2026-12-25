package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/josegonzalez/service-skeleton/server"
	"github.com/rs/zerolog"

	"github.com/josegonzalez/digitalocean-proxy/config"
)

const (
	agentKey  = "agent-key-secret"
	realToken = "real-token-secret"
	small     = "s-1vcpu-1gb"
	large     = "s-1vcpu-2gb"
)

// The config example's sections, by stage, without a budget.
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

// with returns base with over applied. A value of "-" removes an entry.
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

// sizes builds a droplets section with the given per-size limits.
func sizes(limits string) string {
	return "{regions: [nyc3], images: [ubuntu-24-04-x64], sizes: " + limits + "}"
}

// classes builds a volumes section with the given classes and extras.
func classes(list, extra string) string {
	return "{regions: [nyc3], classes: " + list + extra + "}"
}

type recorded struct {
	Method string
	Path   string
	Query  string
	Host   string
	Header http.Header
	Body   string
	TE     []string
	Length int64
}

type fakeDroplet struct {
	ID       int
	Size     string
	Region   string
	NoRegion bool
	NoID     bool
}

type fakeVolume struct {
	ID     string
	GB     int
	Region string
}

// fake is a stand-in for the DigitalOcean API.
type fake struct {
	t   *testing.T
	srv *httptest.Server

	mu         sync.Mutex
	droplets   []fakeDroplet
	volumes    []fakeVolume
	prices     [][2]any // slug, price, in listing order
	counts     map[string]int
	databases  []map[string]any
	clusters   []map[string]any
	requests   []recorded
	status     map[string]int
	handlers   map[string]http.HandlerFunc
	pageCap    int
	ignorePage bool
	endless    bool
	nextID     int
	done       chan struct{}
}

func newFake(t *testing.T) *fake {
	f := &fake{t: t, counts: map[string]int{}, status: map[string]int{}, handlers: map[string]http.HandlerFunc{}, nextID: 1000, done: make(chan struct{})}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(func() {
		close(f.done)
		f.srv.Close()
	})
	return f
}

// on replaces the fake's answer for one method and path.
func (f *fake) on(method, path string, fn http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handlers[method+" "+path] = fn
}

// respond makes the fake answer one method and path with a status.
func (f *fake) respond(method, path string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status[method+" "+path] = status
}

func (f *fake) addDroplets(sizes ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range sizes {
		f.droplets = append(f.droplets, fakeDroplet{ID: len(f.droplets) + 1, Size: s, Region: "nyc3"})
	}
}

func (f *fake) setDropletSize(id int, size string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.droplets {
		if f.droplets[i].ID == id {
			f.droplets[i].Size = size
		}
	}
}

func (f *fake) removeDroplet(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var kept []fakeDroplet
	for _, d := range f.droplets {
		if d.ID != id {
			kept = append(kept, d)
		}
	}
	f.droplets = kept
}

// vid is the ID of the n-th test volume.
func vid(n int) string {
	return fmt.Sprintf("00000000-0000-0000-0000-%012d", n)
}

func (f *fake) addVolumes(gbs ...int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, gb := range gbs {
		f.volumes = append(f.volumes, fakeVolume{ID: vid(len(f.volumes) + 1), GB: gb, Region: "nyc3"})
	}
}

func (f *fake) setVolumeGB(n, gb int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.volumes[n-1].GB = gb
}

func (f *fake) setCount(name string, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.counts[name] = n
}

func (f *fake) setPrices(pairs ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prices = nil
	for i := 0; i+1 < len(pairs); i += 2 {
		f.prices = append(f.prices, [2]any{pairs[i], pairs[i+1]})
	}
}

// seen returns the recorded requests matching a method and path. An empty
// method matches every method.
func (f *fake) seen(method, path string) []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []recorded
	for _, r := range f.requests {
		if (method == "" || r.Method == method) && r.Path == path {
			out = append(out, r)
		}
	}
	return out
}

// writes returns every recorded request that is not a GET.
func (f *fake) writes() []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []recorded
	for _, r := range f.requests {
		if r.Method != http.MethodGet {
			out = append(out, r)
		}
	}
	return out
}

func (f *fake) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fake) page(w http.ResponseWriter, r *http.Request, key string, items []any) {
	perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if perPage <= 0 {
		perPage = 20
	}
	if f.pageCap > 0 && perPage > f.pageCap {
		perPage = f.pageCap
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page <= 0 || f.ignorePage {
		page = 1
	}
	start := (page - 1) * perPage
	end := start + perPage
	if start > len(items) {
		start = len(items)
	}
	if end > len(items) {
		end = len(items)
	}
	out := items[start:end]
	if out == nil {
		out = []any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{key: out, "meta": map[string]int{"total": len(items)}})
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, recorded{
		Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Host: r.Host,
		Header: r.Header.Clone(), Body: string(body), TE: r.TransferEncoding, Length: r.ContentLength,
	})
	key := r.Method + " " + r.URL.Path
	handler := f.handlers[key]
	status := f.status[key]
	f.mu.Unlock()

	if handler != nil {
		r.Body = io.NopCloser(bytes.NewReader(body))
		handler(w, r)
		return
	}
	if status != 0 {
		writeJSON(w, status, map[string]string{"id": "fake", "message": "fake status"})
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	path := r.URL.Path
	switch {
	case r.Method == http.MethodGet && path == "/v2/droplets":
		if f.endless {
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			var items []any
			for i := 0; i < 200; i++ {
				items = append(items, map[string]any{"id": page*1000 + i, "size_slug": small, "region": map[string]string{"slug": "nyc3"}})
			}
			writeJSON(w, http.StatusOK, map[string]any{"droplets": items})
			return
		}
		var items []any
		for _, d := range f.droplets {
			item := map[string]any{"id": d.ID, "size_slug": d.Size, "image": map[string]any{"slug": "ubuntu-24-04-x64"}}
			if !d.NoRegion {
				item["region"] = map[string]string{"slug": d.Region}
			}
			if d.NoID {
				delete(item, "id")
			}
			items = append(items, item)
		}
		f.page(w, r, "droplets", items)
	case r.Method == http.MethodGet && path == "/v2/volumes":
		var items []any
		for _, v := range f.volumes {
			items = append(items, map[string]any{"id": v.ID, "size_gigabytes": v.GB, "region": map[string]string{"slug": v.Region}})
		}
		f.page(w, r, "volumes", items)
	case r.Method == http.MethodGet && path == "/v2/sizes":
		var items []any
		for _, p := range f.prices {
			items = append(items, map[string]any{"slug": p[0], "price_monthly": p[1]})
		}
		f.page(w, r, "sizes", items)
	case r.Method == http.MethodGet && path == "/v2/databases":
		items := make([]any, 0, len(f.databases))
		for _, d := range f.databases {
			items = append(items, d)
		}
		// The database listing has no links or meta.
		perPage := 200
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page <= 0 {
			page = 1
		}
		start := min((page-1)*perPage, len(items))
		end := min(start+perPage, len(items))
		writeJSON(w, http.StatusOK, map[string]any{"databases": items[start:end]})
	case r.Method == http.MethodGet && path == "/v2/kubernetes/clusters":
		items := make([]any, 0, len(f.clusters))
		for _, c := range f.clusters {
			items = append(items, c)
		}
		f.page(w, r, "kubernetes_clusters", items)
	case r.Method == http.MethodGet && path == "/v2/snapshots":
		writeJSON(w, http.StatusOK, map[string]any{"snapshots": []any{}, "meta": map[string]int{"total": f.counts["snapshots:"+r.URL.Query().Get("resource_type")]}})
	case r.Method == http.MethodGet && r.URL.Query().Get("per_page") == "1":
		writeJSON(w, http.StatusOK, map[string]any{"meta": map[string]int{"total": f.counts[strings.TrimPrefix(path, "/v2/")]}})
	case r.Method == http.MethodPost && path == "/v2/droplets":
		var req struct {
			Name   string   `json:"name"`
			Names  []string `json:"names"`
			Size   string   `json:"size"`
			Region string   `json:"region"`
		}
		_ = json.Unmarshal(body, &req)
		n := 1
		if len(req.Names) > 0 {
			n = len(req.Names)
		}
		for i := 0; i < n; i++ {
			f.nextID++
			f.droplets = append(f.droplets, fakeDroplet{ID: f.nextID, Size: req.Size, Region: req.Region})
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"droplet": map[string]any{"id": f.nextID}})
	case r.Method == http.MethodPost && path == "/v2/volumes":
		var req struct {
			GB     int    `json:"size_gigabytes"`
			Region string `json:"region"`
		}
		_ = json.Unmarshal(body, &req)
		f.volumes = append(f.volumes, fakeVolume{ID: vid(len(f.volumes) + 1), GB: req.GB, Region: req.Region})
		writeJSON(w, http.StatusCreated, map[string]any{"volume": map[string]any{}})
	case r.Method == http.MethodPost:
		writeJSON(w, http.StatusCreated, map[string]any{"action": map[string]any{"id": 1, "status": "in-progress"}})
	case r.Method == http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusOK, map[string]any{})
	}
}

// clock is a test clock.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type decision struct {
	Key      string `json:"key"`
	Method   string `json:"method"`
	Path     string `json:"path"`
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	Status   int    `json:"upstream_status"`
	Message  string `json:"message"`
}

// env is a proxy in front of a fake upstream.
type env struct {
	t     *testing.T
	fake  *fake
	h     *Handler
	srv   *httptest.Server
	logs  *syncBuffer
	clock *clock
	cfg   *config.Config

	mu       sync.Mutex
	statuses []int
}

type envOption func(*envSettings)

type envSettings struct {
	top string
}

// top adds top-level config lines, such as pending_timeout.
func top(lines string) envOption {
	return func(s *envSettings) { s.top += lines + "\n" }
}

func newEnv(t *testing.T, sections map[string]string, opts ...envOption) *env {
	t.Helper()
	settings := &envSettings{}
	for _, opt := range opts {
		opt(settings)
	}
	f := newFake(t)
	names := make([]string, 0, len(sections))
	for name := range sections {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	fmt.Fprintf(&b, "upstream: %s\n%skeys:\n  - name: agent-1\n    key_env: K\n    token_env: T\n", f.srv.URL, settings.top)
	for _, name := range names {
		fmt.Fprintf(&b, "    %s: %s\n", name, sections[name])
	}
	cfg, err := config.Load([]byte(b.String()), func(name string) string {
		if name == "K" {
			return agentKey
		}
		return realToken
	})
	if err != nil {
		t.Fatalf("config: %v\n%s", err, b.String())
	}
	e := &env{t: t, fake: f, logs: &syncBuffer{}, clock: &clock{now: time.Unix(1_800_000_000, 0)}, cfg: cfg}
	e.h = New(cfg)
	e.h.Log = zerolog.New(e.logs)
	e.h.Now = e.clock.Now
	engine := server.GetServer()
	e.h.Register(engine)
	// Added after GetServer, so it reads the same status the access logger
	// reads.
	engine.Use(func(c *gin.Context) {
		c.Next()
		e.mu.Lock()
		e.statuses = append(e.statuses, c.Writer.Status())
		e.mu.Unlock()
	})
	e.srv = httptest.NewServer(engine)
	t.Cleanup(e.srv.Close)
	return e
}

type response struct {
	Status int
	Body   string
	Header http.Header
}

func (r response) id() string {
	var e struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(r.Body), &e)
	return e.ID
}

// request builds a request to the proxy with the agent key.
func (e *env) request(ctx context.Context, method, path, body string) *http.Request {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, e.srv.URL+path, reader)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+agentKey)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func (e *env) send(req *http.Request) response {
	e.t.Helper()
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", req.Method, req.URL.Path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(resp.Body)
	return response{Status: resp.StatusCode, Body: string(data), Header: resp.Header}
}

func (e *env) do(method, path, body string) response {
	e.t.Helper()
	return e.send(e.request(context.Background(), method, path, body))
}

// want sends a request and fails unless it gets the status.
func (e *env) want(status int, method, path, body string) response {
	e.t.Helper()
	resp := e.do(method, path, body)
	if resp.Status != status {
		e.t.Fatalf("%s %s %s: got %d %s, want %d", method, path, body, resp.Status, resp.Body, status)
	}
	return resp
}

func (e *env) decisions() []decision {
	var out []decision
	for _, line := range strings.Split(e.logs.String(), "\n") {
		var d decision
		if line == "" || json.Unmarshal([]byte(line), &d) != nil || d.Message != "decision" {
			continue
		}
		out = append(out, d)
	}
	return out
}

// lastDecision returns the newest decision line.
func (e *env) lastDecision() decision {
	e.t.Helper()
	all := e.decisions()
	if len(all) == 0 {
		e.t.Fatal("no decision line")
	}
	return all[len(all)-1]
}

// eventually waits for cond with a deadline.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func dropletJSON(kv ...any) string {
	m := map[string]any{"name": "a", "size": small, "region": "nyc3", "image": "ubuntu-24-04-x64"}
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

func resize(size string) string {
	return `{"type":"resize","size":"` + size + `"}`
}

func volumeJSON(gb int) string {
	return fmt.Sprintf(`{"name":"v","region":"nyc3","size_gigabytes":%d}`, gb)
}

func volumeResize(gb int) string {
	return fmt.Sprintf(`{"type":"resize","size_gigabytes":%d,"region":"nyc3"}`, gb)
}

func dropletAction(id int) string {
	return fmt.Sprintf("/v2/droplets/%d/actions", id)
}

func volumeAction(n int) string {
	return "/v2/volumes/" + vid(n) + "/actions"
}
