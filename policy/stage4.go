package policy

import (
	"encoding/json"
	"strconv"

	"github.com/josegonzalez/digitalocean-proxy/config"
)

var clusterCreateFields = []string{
	"name", "region", "version", "tags", "vpc_uuid", "worker_subnet_uuid", "cluster_subnet", "service_subnet", "ha",
	"node_pools", "maintenance_policy", "auto_upgrade", "surge_upgrade", "control_plane_firewall",
	"cluster_autoscaler_configuration", "routing_agent", "amd_gpu_device_plugin",
	"amd_gpu_device_metrics_exporter_plugin", "nvidia_gpu_device_plugin", "nvidia_gpu_dra_driver",
	"amd_gpu_dra_driver", "rdma_shared_dev_plugin", "coredns_autoscaler", "sso", "p2p_oci_registry_plugin",
	"nfs_csi_plugin", "isolated_workers", "max_pods_per_node", "gpu_operator_ready", "insights",
}

var clusterUpdateFields = []string{
	"name", "tags", "maintenance_policy", "auto_upgrade", "surge_upgrade", "control_plane_firewall",
	"cluster_autoscaler_configuration", "routing_agent", "amd_gpu_device_plugin",
	"amd_gpu_device_metrics_exporter_plugin", "nvidia_gpu_device_plugin", "nvidia_gpu_dra_driver",
	"amd_gpu_dra_driver", "rdma_shared_dev_plugin", "coredns_autoscaler", "sso", "p2p_oci_registry_plugin",
	"nfs_csi_plugin", "ha", "gpu_operator_ready",
}

var poolCreateFields = []string{"name", "size", "count", "tags", "labels", "taints", "auto_scale", "min_nodes", "max_nodes", "gpu_partition_mode"}

var poolUpdateFields = []string{"name", "count", "tags", "labels", "taints", "auto_scale", "min_nodes", "max_nodes"}

// PoolNodes is a node pool's node count for limits: count without
// autoscaling, and the largest of max_nodes, min_nodes and count with it.
func PoolNodes(autoScale bool, count, minNodes, maxNodes int) int {
	if !autoScale {
		return count
	}
	nodes := count
	if minNodes > nodes {
		nodes = minNodes
	}
	if maxNodes > nodes {
		nodes = maxNodes
	}
	return nodes
}

func init() {
	for _, p := range []string{
		"/v2/kubernetes/options", "/v2/kubernetes/clusters", "/v2/kubernetes/clusters/{uuid}",
		"/v2/kubernetes/clusters/{uuid}/upgrades", "/v2/kubernetes/clusters/{uuid}/node_pools",
		"/v2/kubernetes/clusters/{uuid}/node_pools/{uuid}",
		"/v2/kubernetes/clusters/{uuid}/destroy_with_associated_resources",
	} {
		add("GET", p, "kubernetes", scopes("kubernetes:read"))
	}
	add("GET", "/v2/kubernetes/clusters/{uuid}/credentials", "kubernetes", scopes("kubernetes:access_cluster"))
	add("GET", "/v2/kubernetes/clusters/{uuid}/kubeconfig", "kubernetes", scopes("kubernetes:access_cluster"))
	add("POST", "/v2/kubernetes/clusters", "kubernetes",
		scopesUnlessCapped(func(k *config.Key) bool { return isZero(k.Kubernetes.Max) }, "kubernetes:create"),
		fields(clusterCreateFields...), static(clusterCreateStatic), needs(clusterNeeds), dynamic(clusterCreateDynamic),
	)
	add("PUT", "/v2/kubernetes/clusters/{uuid}", "kubernetes", scopes("kubernetes:update"), fields(clusterUpdateFields...), static(func(r *Request) *Rejection {
		return highAvailability(r, false)
	}))
	add("POST", "/v2/kubernetes/clusters/{uuid}/node_pools", "kubernetes",
		scopes("kubernetes:update"),
		fields(poolCreateFields...),
		static(func(r *Request) *Rejection {
			_, rej := newPool(r, r.Body)
			return rej
		}),
		needs(clusterNeeds),
		dynamic(func(r *Request, st *State) *Rejection {
			pool, _ := newPool(r, r.Body)
			return poolsFit(r, st, []requestedPool{pool})
		}),
	)
	add("PUT", "/v2/kubernetes/clusters/{uuid}/node_pools/{uuid}", "kubernetes",
		scopes("kubernetes:update"),
		fields(poolUpdateFields...),
		static(func(r *Request) *Rejection {
			_, rej := poolNumbers(r.Body, Pool{})
			return rej
		}),
		needs(clusterNeeds), dynamic(poolUpdateDynamic), effect(poolUpdateEffect),
	)
	add("POST", "/v2/kubernetes/clusters/{uuid}/upgrade", "kubernetes", scopes("kubernetes:update"))
	add("DELETE", "/v2/kubernetes/clusters/{uuid}", "kubernetes", scopes("kubernetes:delete"))
	add("DELETE", "/v2/kubernetes/clusters/{uuid}/node_pools/{uuid}", "kubernetes", scopes("kubernetes:update"))
	add("DELETE", "/v2/kubernetes/clusters/{uuid}/destroy_with_associated_resources/dangerous", "kubernetes", scopes("kubernetes:delete"))
}

func clusterNeeds(r *Request) Needs {
	n := Needs{Clusters: true}
	budgetNeeds(r, &n)
	return n
}

// highAvailability checks the ha field. On a create it must be present and
// false unless the key allows it, because DigitalOcean turns it on by
// default for newer versions when it is left out.
func highAvailability(r *Request, required bool) *Rejection {
	if !r.has("ha") {
		if required && !r.Key.Kubernetes.HA {
			return invalid("ha must be set to false")
		}
		return nil
	}
	ha, rej := r.boolean("ha")
	if rej != nil {
		return rej
	}
	if ha && !r.Key.Kubernetes.HA {
		return invalid("high availability is not allowed")
	}
	return nil
}

type requestedPool struct {
	size  string
	nodes int
}

// poolNumbers reads a pool's count and autoscaling fields, falling back to
// base for absent ones, and returns its node count for limits.
func poolNumbers(m map[string]json.RawMessage, base Pool) (int, *Rejection) {
	autoScale, count, minNodes, maxNodes := base.AutoScale, base.Count, base.MinNodes, base.MaxNodes
	var rej *Rejection
	if present(m["auto_scale"]) {
		if autoScale, rej = rawBool(m["auto_scale"], "auto_scale"); rej != nil {
			return 0, rej
		}
	}
	for field, target := range map[string]*int{"count": &count, "min_nodes": &minNodes, "max_nodes": &maxNodes} {
		if !present(m[field]) {
			continue
		}
		if *target, rej = rawInt(m[field], field); rej != nil {
			return 0, rej
		}
		if *target < 0 {
			return 0, invalid("%s must not be negative", field)
		}
	}
	return PoolNodes(autoScale, count, minNodes, maxNodes), nil
}

// newPool checks the fields of a pool being created.
func newPool(r *Request, m map[string]json.RawMessage) (requestedPool, *Rejection) {
	size, rej := rawString(m["size"], "size")
	if rej != nil {
		return requestedPool{}, rej
	}
	if _, ok := r.Key.Kubernetes.NodeSizes[size]; !ok {
		return requestedPool{}, invalid("node size %q is not allowed", size)
	}
	nodes, rej := poolNumbers(m, Pool{})
	if rej != nil {
		return requestedPool{}, rej
	}
	if nodes < 1 {
		return requestedPool{}, invalid("a node pool needs at least 1 node")
	}
	return requestedPool{size: size, nodes: nodes}, nil
}

// clusterPools decodes, checks and re-encodes node_pools.
func clusterPools(r *Request) ([]requestedPool, *Rejection) {
	var raw []json.RawMessage
	if err := json.Unmarshal(r.Body["node_pools"], &raw); err != nil || len(raw) == 0 {
		return nil, invalid("node_pools must be a non-empty list")
	}
	var pools []requestedPool
	encoded := make([]json.RawMessage, 0, len(raw))
	for i, item := range raw {
		m, rej := decodeObject(item, poolCreateFields, "node_pools["+strconv.Itoa(i)+"]: ")
		if rej != nil {
			return nil, rej
		}
		pool, rej := newPool(r, m)
		if rej != nil {
			return nil, rej
		}
		pools = append(pools, pool)
		out, err := json.Marshal(m)
		if err != nil {
			return nil, invalid("node_pools could not be encoded")
		}
		encoded = append(encoded, out)
	}
	out, err := json.Marshal(encoded)
	if err != nil {
		return nil, invalid("node_pools could not be encoded")
	}
	r.Body["node_pools"] = out
	return pools, nil
}

func clusterCreateStatic(r *Request) *Rejection {
	if rej := regionAllowed(r, r.Key.Kubernetes.Regions); rej != nil {
		return rej
	}
	if rej := highAvailability(r, true); rej != nil {
		return rej
	}
	_, rej := clusterPools(r)
	return rej
}

// sizeNodes returns the nodes of a size, leaving one pool out.
func sizeNodes(st *State, size, exceptPool string) int {
	total := 0
	for _, c := range st.Clusters {
		for _, p := range c.Pools {
			if p.Size == size && p.ID != exceptPool {
				total += p.Nodes
			}
		}
	}
	return total
}

// poolsFit checks new pools against the per-size node limits and the budget.
func poolsFit(r *Request, st *State, pools []requestedPool) *Rejection {
	requested := map[string]int{}
	for _, p := range pools {
		requested[p.size] += p.nodes
	}
	for size, nodes := range requested {
		limit := *r.Key.Kubernetes.NodeSizes[size].Max
		if have := sizeNodes(st, size, ""); have+nodes > limit {
			return invalid("node size %q: %d nodes exist, %d requested and the limit is %d", size, have, nodes, limit)
		}
	}
	return budgetCheck(r, st, func() (float64, *Rejection) {
		total := 0.0
		for size, nodes := range requested {
			unit, rej := price(st, size)
			if rej != nil {
				return 0, rej
			}
			total += unit * float64(nodes)
		}
		return total, nil
	})
}

func clusterCreateDynamic(r *Request, st *State) *Rejection {
	if limit := *r.Key.Kubernetes.Max; len(st.Clusters)+1 > limit {
		return invalid("Kubernetes clusters: %d exist and the limit is %d", len(st.Clusters), limit)
	}
	pools, rej := clusterPools(r)
	if rej != nil {
		return rej
	}
	return poolsFit(r, st, pools)
}

func findPool(r *Request, st *State) (*Pool, *Rejection) {
	for i := range st.Clusters {
		if st.Clusters[i].ID != r.Params[0] {
			continue
		}
		for j := range st.Clusters[i].Pools {
			if st.Clusters[i].Pools[j].ID == r.Params[1] {
				return &st.Clusters[i].Pools[j], nil
			}
		}
	}
	return nil, invalid("node pool %s is not in the team's cluster listing", r.Params[1])
}

func poolUpdateDynamic(r *Request, st *State) *Rejection {
	pool, rej := findPool(r, st)
	if rej != nil {
		return rej
	}
	nodes, rej := poolNumbers(r.Body, *pool)
	if rej != nil {
		return rej
	}
	if nodes < 1 {
		return invalid("a node pool needs at least 1 node")
	}
	if nodes <= pool.Nodes {
		return nil
	}
	limit, ok := r.Key.Kubernetes.NodeSizes[pool.Size]
	if !ok {
		return invalid("node pool %s has size %q, which is not in the policy", pool.ID, pool.Size)
	}
	if have := sizeNodes(st, pool.Size, pool.ID); have+nodes > *limit.Max {
		return invalid("node size %q: %d other nodes exist, %d requested and the limit is %d", pool.Size, have, nodes, *limit.Max)
	}
	return budgetCheck(r, st, func() (float64, *Rejection) {
		unit, rej := price(st, pool.Size)
		return unit * float64(nodes-pool.Nodes), rej
	})
}

// poolUpdateEffect records the pool's new node count. Absent fields fall
// back to the pool's listed values. Without a listing, which only happens in
// audit mode after a failed lookup, the count is the largest the body alone
// can mean.
func poolUpdateEffect(r *Request, st *State) *Effect {
	base := Pool{AutoScale: true}
	if st != nil {
		if pool, rej := findPool(r, st); rej == nil {
			base = *pool
		}
	}
	nodes, _ := poolNumbers(r.Body, base)
	return &Effect{Kind: EffectPoolNodes, ID: r.Params[1], Value: strconv.Itoa(nodes)}
}
