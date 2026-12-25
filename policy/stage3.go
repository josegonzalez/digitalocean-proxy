package policy

import (
	"encoding/json"
	"strconv"

	"github.com/josegonzalez/digitalocean-proxy/config"
)

var autoscaleFields = []string{"enabled", "threshold_percent", "increment_gib"}

// DatabaseValue is the pending value recorded for a database resize.
func DatabaseValue(size string, nodes int) string {
	return size + "|" + strconv.Itoa(nodes)
}

func init() {
	for _, p := range []string{
		"/v2/databases", "/v2/databases/options", "/v2/databases/{uuid}", "/v2/databases/{uuid}/eviction_policy",
		"/v2/databases/{uuid}/sql_mode", "/v2/databases/{uuid}/autoscale", "/v2/databases/{uuid}/firewall",
		"/v2/databases/{uuid}/config",
	} {
		add("GET", p, "databases", scopes("database:read"))
	}
	add("DELETE", "/v2/databases/{uuid}", "databases", scopes("database:delete"))
	add("POST", "/v2/databases", "databases",
		scopesUnlessCapped(func(k *config.Key) bool { return isZero(k.Databases.Max) }, "database:create"),
		fields("name", "engine", "version", "size", "region", "num_nodes", "private_network_uuid", "tags",
			"backup_restore", "project_id", "storage_size_mib", "storage_autoscale", "rules", "do_settings"),
		static(databaseCreateStatic), needs(databaseNeeds), dynamic(databaseCreateDynamic),
	)
	add("PUT", "/v2/databases/{uuid}/resize", "databases",
		scopes("database:update"),
		fields("size", "num_nodes", "storage_size_mib"),
		static(databaseResizeStatic), needs(databaseNeeds), dynamic(databaseResizeDynamic),
		effect(func(r *Request, _ *State) *Effect {
			return &Effect{Kind: EffectDatabase, ID: r.Params[0], Value: DatabaseValue(r.s("size"), r.n("num_nodes"))}
		}),
	)
	add("PUT", "/v2/databases/{uuid}/migrate", "databases",
		scopes("database:update"),
		fields("region", "private_network_uuid"),
		static(func(r *Request) *Rejection {
			_, rej := r.str("region")
			return rej
		}),
		needs(databaseNeeds), dynamic(databaseMigrateDynamic),
		effect(func(r *Request, _ *State) *Effect {
			return &Effect{Kind: EffectDatabaseRegion, ID: r.Params[0], Value: r.s("region")}
		}),
	)
	add("PUT", "/v2/databases/{uuid}/autoscale", "databases", scopes("database:update"), fields("storage"), static(func(r *Request) *Rejection {
		if !r.has("storage") {
			return invalid("storage is required")
		}
		return autoscaleOff(r, "storage")
	}))

	for _, sub := range []string{"maintenance", "eviction_policy", "sql_mode", "upgrade", "firewall"} {
		add("PUT", "/v2/databases/{uuid}/"+sub, "databases", scopes("database:update"))
	}
	add("PATCH", "/v2/databases/{uuid}/config", "databases", scopes("database:update"))
	for _, sub := range []string{"dbs", "users", "pools", "topics"} {
		addAll([]string{"GET", "POST"}, "/v2/databases/{uuid}/"+sub, "databases",
			perMethod("GET", "database:read", "POST", "database:create"))
		addAll([]string{"GET", "PUT", "DELETE"}, "/v2/databases/{uuid}/"+sub+"/{name}", "databases",
			perMethod("GET", "database:read", "PUT", "database:update", "DELETE", "database:delete"))
	}
	add("POST", "/v2/databases/{uuid}/users/{name}/reset_auth", "databases", scopes("database:update"))
}

func databaseNeeds(*Request) Needs { return Needs{Databases: true} }

// autoscaleOff checks a storage autoscale object and re-encodes it. It must
// say enabled: false.
func autoscaleOff(r *Request, field string) *Rejection {
	obj, rej := decodeObject(r.Body[field], autoscaleFields, field+": ")
	if rej != nil {
		return rej
	}
	if !present(obj["enabled"]) {
		return invalid("%s.enabled is required and must be false", field)
	}
	enabled, rej := rawBool(obj["enabled"], field+".enabled")
	if rej != nil {
		return rej
	}
	if enabled {
		return invalid("storage autoscaling is not allowed")
	}
	encoded, err := json.Marshal(obj)
	if err != nil {
		return invalid("%s could not be encoded", field)
	}
	r.Body[field] = encoded
	return nil
}

func databaseStorage(r *Request) *Rejection {
	if !r.has("storage_size_mib") {
		return nil
	}
	size, rej := r.integer("storage_size_mib")
	if rej != nil {
		return rej
	}
	limit := r.Key.Databases.MaxStorageMiB
	if limit == nil {
		return invalid("storage_size_mib is not allowed, the policy sets no max_storage_mib")
	}
	if size > *limit {
		return invalid("storage_size_mib %d is over the limit of %d", size, *limit)
	}
	return nil
}

// databaseSize checks the required size and num_nodes fields.
func databaseSize(r *Request) (*config.DatabaseSize, *Rejection) {
	size, rej := r.str("size")
	if rej != nil {
		return nil, rej
	}
	limit, ok := r.Key.Databases.Sizes[size]
	if !ok {
		return nil, invalid("database size %q is not allowed", size)
	}
	nodes, rej := r.integer("num_nodes")
	if rej != nil {
		return nil, rej
	}
	if nodes < 1 {
		return nil, invalid("num_nodes must be at least 1")
	}
	return limit, databaseStorage(r)
}

func databaseCreateStatic(r *Request) *Rejection {
	limit, rej := databaseSize(r)
	if rej != nil {
		return rej
	}
	engine, rej := r.str("engine")
	if rej != nil {
		return rej
	}
	if !contains(limit.Engines, engine) {
		return invalid("engine %q is not allowed for database size %q", engine, r.s("size"))
	}
	region, rej := r.str("region")
	if rej != nil {
		return rej
	}
	if !contains(limit.Regions, region) {
		return invalid("region %q is not allowed for database size %q", region, r.s("size"))
	}
	if r.has("backup_restore") {
		return invalid("databases can't be created from a backup")
	}
	if r.has("storage_autoscale") {
		return autoscaleOff(r, "storage_autoscale")
	}
	return nil
}

// databaseNodes returns the nodes of a size, leaving one cluster out.
func databaseNodes(st *State, size, except string) int {
	total := 0
	for _, db := range st.Databases {
		if db.ID != except && contains(db.Sizes, size) {
			total += db.Nodes
		}
	}
	return total
}

func databaseNodeLimit(r *Request, st *State, except string) *Rejection {
	size, nodes := r.s("size"), r.n("num_nodes")
	limit := *r.Key.Databases.Sizes[size].Max
	if have := databaseNodes(st, size, except); have+nodes > limit {
		return invalid("database size %q: %d nodes exist, %d requested and the limit is %d", size, have, nodes, limit)
	}
	return nil
}

func databaseCreateDynamic(r *Request, st *State) *Rejection {
	if rej := databaseNodeLimit(r, st, ""); rej != nil {
		return rej
	}
	if limit := r.Key.Databases.Max; limit != nil && len(st.Databases)+1 > *limit {
		return invalid("database clusters: %d exist and the limit is %d", len(st.Databases), *limit)
	}
	return nil
}

func databaseResizeStatic(r *Request) *Rejection {
	_, rej := databaseSize(r)
	return rej
}

func findDatabase(r *Request, st *State) (*Database, *Rejection) {
	for i := range st.Databases {
		if st.Databases[i].ID == r.Params[0] {
			return &st.Databases[i], nil
		}
	}
	return nil, invalid("database %s is not in the team's database listing", r.Params[0])
}

func databaseResizeDynamic(r *Request, st *State) *Rejection {
	db, rej := findDatabase(r, st)
	if rej != nil {
		return rej
	}
	size := r.s("size")
	limit := r.Key.Databases.Sizes[size]
	if !contains(limit.Engines, db.Engine) {
		return invalid("engine %q is not allowed for database size %q", db.Engine, size)
	}
	for _, region := range db.Regions {
		if !contains(limit.Regions, region) {
			return invalid("region %q is not allowed for database size %q", region, size)
		}
	}
	return databaseNodeLimit(r, st, db.ID)
}

func databaseMigrateDynamic(r *Request, st *State) *Rejection {
	db, rej := findDatabase(r, st)
	if rej != nil {
		return rej
	}
	region := r.s("region")
	for _, size := range db.Sizes {
		limit, ok := r.Key.Databases.Sizes[size]
		if !ok {
			return invalid("database %s has size %q, which is not in the policy", db.ID, size)
		}
		if !contains(limit.Regions, region) {
			return invalid("region %q is not allowed for database size %q", region, size)
		}
	}
	return nil
}
