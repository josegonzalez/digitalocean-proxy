// Package policy holds the route table and the checks run against a request.
// It makes no network calls: the caller fetches what a check needs and passes
// it in as State.
package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"regexp"
	"strings"

	"github.com/josegonzalez/digitalocean-proxy/config"
)

// Rejection says why a request is refused and with which status.
type Rejection struct {
	Status int
	Reason string
}

func forbidden(format string, args ...any) *Rejection {
	return &Rejection{Status: http.StatusForbidden, Reason: fmt.Sprintf(format, args...)}
}

func invalid(format string, args ...any) *Rejection {
	return &Rejection{Status: http.StatusUnprocessableEntity, Reason: fmt.Sprintf(format, args...)}
}

// EffectKind names a change the proxy tracks after forwarding.
type EffectKind string

// The tracked changes.
const (
	EffectDropletSize    EffectKind = "droplet_size"
	EffectVolumeGB       EffectKind = "volume_gb"
	EffectDatabase       EffectKind = "database"
	EffectDatabaseRegion EffectKind = "database_region"
	EffectPoolNodes      EffectKind = "pool_nodes"
	EffectSnapshotUp     EffectKind = "snapshot_up"
	EffectSnapshotDown   EffectKind = "snapshot_down"
)

// Effect is a change to record once the request has been forwarded.
type Effect struct {
	Kind  EffectKind
	ID    string
	Value string
}

// Needs lists what a route's lookup checks read.
type Needs struct {
	Droplets  bool
	Volumes   bool
	Prices    bool
	Databases bool
	Clusters  bool
	Counts    []string
}

// Any reports whether the route has a lookup check at all.
func (n Needs) Any() bool {
	return n.Droplets || n.Volumes || n.Prices || n.Databases || n.Clusters || len(n.Counts) > 0
}

// Count names, and the collection each one is read from.
const (
	CountFirewalls        = "firewalls"
	CountVPCs             = "vpcs"
	CountDomains          = "domains"
	CountReservedIPs      = "reserved_ips"
	CountLoadBalancers    = "load_balancers"
	CountProjects         = "projects"
	CountDropletSnapshots = "droplet_snapshots"
	CountVolumeSnapshots  = "volume_snapshots"
)

// CountPaths maps a count name to the path and query its total is read from.
var CountPaths = map[string]string{
	CountFirewalls:        "/v2/firewalls",
	CountVPCs:             "/v2/vpcs",
	CountDomains:          "/v2/domains",
	CountReservedIPs:      "/v2/reserved_ips",
	CountLoadBalancers:    "/v2/load_balancers",
	CountProjects:         "/v2/projects",
	CountDropletSnapshots: "/v2/snapshots?resource_type=droplet",
	CountVolumeSnapshots:  "/v2/snapshots?resource_type=volume",
}

// State is what the team currently has, with pending changes merged in.
type State struct {
	Droplets  []Droplet
	Volumes   []Volume
	Prices    map[string]float64
	Counts    map[string]int
	Databases []Database
	Clusters  []Cluster
}

// Droplet is a listed Droplet. Sizes holds its listed size and every pending one.
type Droplet struct {
	ID     string
	Sizes  []string
	Region string
}

// Volume is a listed volume. GBs holds its listed size and every pending one.
type Volume struct {
	ID     string
	GBs    []int
	Region string
}

// Database is a listed cluster. Sizes and Regions include pending values, and
// Nodes is the larger of the listed and pending node counts.
type Database struct {
	ID      string
	Engine  string
	Sizes   []string
	Regions []string
	Nodes   int
}

// Cluster is a listed Kubernetes cluster.
type Cluster struct {
	ID    string
	Pools []Pool
}

// Pool is a node pool. Nodes is its node count for limits, with pending
// values merged in, and DropletIDs the Droplets backing it.
type Pool struct {
	ID         string
	Size       string
	Nodes      int
	Count      int
	AutoScale  bool
	MinNodes   int
	MaxNodes   int
	DropletIDs []string
}

// Request is one matched request moving through the checks.
type Request struct {
	Config *config.Config
	Key    *config.Key
	Route  *Route
	Params []string
	Body   map[string]json.RawMessage
}

// Route is one entry of the route table.
type Route struct {
	Method  string
	Pattern string
	segs    []segment

	section string
	write   bool
	fields  []string
	static  func(*Request) *Rejection
	needs   func(*Request) Needs
	dynamic func(*Request, *State) *Rejection
	effect  func(*Request, *State) *Effect

	// scopes returns the DigitalOcean token scopes the route needs for a
	// key. It returns none when the key's policy can never let the route
	// through.
	scopes func(*config.Key) []string
}

type segment struct {
	literal string
	re      *regexp.Regexp
}

const uuidRe = `[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`

var placeholders = map[string]string{
	"int":         `[0-9]+`,
	"uuid":        uuidRe,
	"ip":          `[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}`,
	"slug":        `[A-Za-z0-9.-]+`,
	"fingerprint": `[0-9]+|[0-9a-fA-F]{2}(:[0-9a-fA-F]{2})+`,
	"domain":      `[a-z0-9.-]+`,
	"tag":         `[A-Za-z0-9_:-]+`,
	"name":        `[A-Za-z0-9._-]+`,
	"snapshot":    `[0-9]+|` + uuidRe,
}

var routes []*Route

type option func(*Route)

func add(method, pattern, section string, opts ...option) {
	r := &Route{Method: method, Pattern: pattern, section: section}
	for _, part := range strings.Split(pattern, "/") {
		if strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}") {
			expr, ok := placeholders[part[1:len(part)-1]]
			if !ok {
				panic("policy: unknown placeholder in " + pattern)
			}
			r.segs = append(r.segs, segment{re: regexp.MustCompile(`^(?:` + expr + `)$`)})
			continue
		}
		r.segs = append(r.segs, segment{literal: part})
	}
	for _, opt := range opts {
		opt(r)
	}
	routes = append(routes, r)
}

// addAll registers the same route for several methods.
func addAll(methods []string, pattern, section string, opts ...option) {
	for _, m := range methods {
		add(m, pattern, section, opts...)
	}
}

func write() option                              { return func(r *Route) { r.write = true } }
func fields(names ...string) option              { return func(r *Route) { r.fields = names } }
func static(fn func(*Request) *Rejection) option { return func(r *Route) { r.static = fn } }
func needs(fn func(*Request) Needs) option       { return func(r *Route) { r.needs = fn } }
func dynamic(fn func(*Request, *State) *Rejection) option {
	return func(r *Route) { r.dynamic = fn }
}
func effect(fn func(*Request, *State) *Effect) option { return func(r *Route) { r.effect = fn } }

// scopes sets the DigitalOcean scopes the route needs.
func scopes(names ...string) option {
	return scopesFor(func(*config.Key) []string { return names })
}

// scopesFor sets scopes that depend on the key's policy.
func scopesFor(fn func(*config.Key) []string) option {
	return func(r *Route) { r.scopes = fn }
}

// scopesUnlessCapped sets the scopes of a create route that a cap of 0 in
// the key's policy closes. A closed route needs no scope.
func scopesUnlessCapped(capped func(*config.Key) bool, names ...string) option {
	return scopesFor(func(k *config.Key) []string {
		if capped(k) {
			return nil
		}
		return names
	})
}

// perMethod sets one scope per method, given as method, scope pairs. It is
// for a route registered for several methods with addAll.
func perMethod(pairs ...string) option {
	return func(r *Route) {
		for i := 0; i+1 < len(pairs); i += 2 {
			if pairs[i] == r.Method {
				name := pairs[i+1]
				r.scopes = func(*config.Key) []string { return []string{name} }
			}
		}
	}
}

// isZero reports whether an optional cap is set to 0.
func isZero(limit *int) bool {
	return limit != nil && *limit == 0
}

// Match finds the route for a method and path. The path must already have
// passed the path form check.
func Match(method, path string) (*Route, []string) {
	parts := strings.Split(path, "/")
	for _, r := range routes {
		if r.Method != method || len(r.segs) != len(parts) {
			continue
		}
		var params []string
		ok := true
		for i, s := range r.segs {
			if s.re == nil {
				if s.literal != parts[i] {
					ok = false
					break
				}
				continue
			}
			if !s.re.MatchString(parts[i]) {
				ok = false
				break
			}
			params = append(params, parts[i])
		}
		if ok {
			return r, params
		}
	}
	return nil, nil
}

// PathFormOK reports whether a request path is in the one form the proxy
// accepts. rawPath is URL.RawPath.
func PathFormOK(path, rawPath string) bool {
	if rawPath != "" || path == "" || path[0] != '/' {
		return false
	}
	if strings.Contains(path, "%") || strings.Contains(path, "//") || (len(path) > 1 && strings.HasSuffix(path, "/")) {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

// hasSection reports whether the key's policy has the named section.
func hasSection(k *config.Key, section string) bool {
	switch section {
	case "":
		return true
	case "droplets":
		return k.Droplets != nil
	case "volumes":
		return k.Volumes != nil
	case "firewalls":
		return k.Firewalls != nil
	case "vpcs":
		return k.VPCs != nil
	case "domains":
		return k.Domains != nil
	case "reserved_ips":
		return k.ReservedIPs != nil
	case "ssh_keys":
		return k.SSHKeys != nil
	case "tags":
		return k.Tags != nil
	case "load_balancers":
		return k.LoadBalancers != nil
	case "projects":
		return k.Projects != nil
	case "snapshots":
		return k.Snapshots != nil
	case "databases":
		return k.Databases != nil
	case "kubernetes":
		return k.Kubernetes != nil
	}
	return false
}

func writable(k *config.Key, section string) bool {
	switch section {
	case "ssh_keys":
		return k.SSHKeys != nil && k.SSHKeys.Access == "write"
	case "tags":
		return k.Tags != nil && k.Tags.Access == "write"
	}
	return true
}

// Prepare runs the checks that need no lookup: the route match, the section,
// the content type, unknown fields and body values against the policy. It
// returns the request for the lookup checks, or a rejection.
func Prepare(cfg *config.Config, key *config.Key, method, path, contentType string, body []byte) (*Request, *Rejection) {
	route, params := Match(method, path)
	if route == nil {
		return nil, forbidden("%s %s is not allowed", method, path)
	}
	if !hasSection(key, route.section) {
		return nil, forbidden("the %s section is not in this key's policy", route.section)
	}
	if route.write && !writable(key, route.section) {
		return nil, forbidden("%s access is read-only", route.section)
	}
	req := &Request{Config: cfg, Key: key, Route: route, Params: params}
	if route.fields != nil {
		if rej := req.decode(contentType, body); rej != nil {
			return nil, rej
		}
	}
	if route.static != nil {
		if rej := route.static(req); rej != nil {
			return nil, rej
		}
	}
	return req, nil
}

func (r *Request) decode(contentType string, body []byte) *Rejection {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "application/json" {
		return invalid("Content-Type must be application/json")
	}
	fieldsMap, rej := decodeObject(body, r.Route.fields, "")
	if rej != nil {
		return rej
	}
	r.Body = fieldsMap
	return nil
}

// decodeObject decodes a JSON object into its raw fields and rejects any
// field that is not allowed. Keys are matched in their exact case.
func decodeObject(data []byte, allowed []string, where string) (map[string]json.RawMessage, *Rejection) {
	var m map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&m); err != nil || m == nil {
		return nil, invalid("%sbody must be a JSON object", where)
	}
	if dec.More() {
		return nil, invalid("%sbody must be a single JSON object", where)
	}
	for name := range m {
		ok := false
		for _, a := range allowed {
			if a == name {
				ok = true
				break
			}
		}
		if !ok {
			return nil, invalid("%sunknown field %q", where, name)
		}
	}
	return m, nil
}

// Needs returns the lookups the request's checks read.
func (r *Request) Needs() Needs {
	if r.Route.needs == nil {
		return Needs{}
	}
	return r.Route.needs(r)
}

// Decide runs the lookup checks against the team's current state.
func (r *Request) Decide(st *State) *Rejection {
	if r.Route.dynamic == nil {
		return nil
	}
	return r.Route.dynamic(r, st)
}

// Effect returns the change to record once the request has been forwarded.
// st is the state the lookup checks ran against, or nil when there was no
// lookup or it failed.
func (r *Request) Effect(st *State) *Effect {
	if r.Route.effect == nil {
		return nil
	}
	return r.Route.effect(r, st)
}

// EncodedBody returns the body to forward, or nil when the route forwards
// the body as received.
func (r *Request) EncodedBody() []byte {
	if r.Body == nil {
		return nil
	}
	out, err := json.Marshal(r.Body)
	if err != nil {
		return nil
	}
	return out
}

// has reports whether a field is present and not null.
func (r *Request) has(field string) bool {
	return present(r.Body[field])
}

func present(raw json.RawMessage) bool {
	return raw != nil && string(bytes.TrimSpace(raw)) != "null"
}

var integerRe = regexp.MustCompile(`^-?[0-9]+$`)

func rawString(raw json.RawMessage, field string) (string, *Rejection) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", invalid("%s must be a string", field)
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", invalid("%s must be a string", field)
	}
	return s, nil
}

func rawInt(raw json.RawMessage, field string) (int, *Rejection) {
	trimmed := bytes.TrimSpace(raw)
	if !integerRe.Match(trimmed) || len(trimmed) > 12 {
		return 0, invalid("%s must be an integer", field)
	}
	var n int
	if err := json.Unmarshal(trimmed, &n); err != nil {
		return 0, invalid("%s must be an integer", field)
	}
	return n, nil
}

func rawBool(raw json.RawMessage, field string) (bool, *Rejection) {
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, invalid("%s must be a boolean", field)
}

func (r *Request) str(field string) (string, *Rejection) {
	return rawString(r.Body[field], field)
}

func (r *Request) integer(field string) (int, *Rejection) {
	return rawInt(r.Body[field], field)
}

func (r *Request) boolean(field string) (bool, *Rejection) {
	return rawBool(r.Body[field], field)
}

// s and n read a field that a static check has already validated.
func (r *Request) s(field string) string {
	v, _ := r.str(field)
	return v
}

func (r *Request) n(field string) int {
	v, _ := r.integer(field)
	return v
}

func contains(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}

// countLimit builds the lookup check for a section limited by a count.
func countLimit(name string, limit func(*config.Key) *int) []option {
	return []option{
		needs(func(r *Request) Needs {
			if limit(r.Key) == nil {
				return Needs{}
			}
			return Needs{Counts: []string{name}}
		}),
		dynamic(func(r *Request, st *State) *Rejection {
			return overCount(name, limit(r.Key), st)
		}),
	}
}

func overCount(name string, limit *int, st *State) *Rejection {
	if limit == nil {
		return nil
	}
	if st.Counts[name]+1 > *limit {
		return invalid("%s: %d exist and the limit is %d", name, st.Counts[name], *limit)
	}
	return nil
}

// join merges option lists.
func join(lists ...[]option) []option {
	var out []option
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}
