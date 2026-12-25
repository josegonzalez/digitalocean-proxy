package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/josegonzalez/digitalocean-proxy/config"
	"github.com/josegonzalez/digitalocean-proxy/policy"
	"github.com/josegonzalez/digitalocean-proxy/upstream"
)

// priceTTL is how long the size price list is cached.
const priceTTL = time.Hour

type pendingValue struct {
	value string
	at    time.Time
}

// keyState is what the proxy remembers for one key.
type keyState struct {
	key *config.Key

	// requests serialises every request of the key that has a lookup check,
	// from its first lookup to the end of the forwarded call.
	requests sync.Mutex

	// mu guards everything below. A route without a lookup check can change
	// the floor, so it has its own lock.
	mu           sync.Mutex
	pending      map[policy.EffectKind]map[string][]pendingValue
	floor        int
	floorExpires time.Time
	prices       map[string]float64
	pricesAt     time.Time
}

func newKeyState(key *config.Key) *keyState {
	return &keyState{key: key, pending: map[policy.EffectKind]map[string][]pendingValue{}}
}

// merge prunes the pending values of kind against a listing and returns what
// is left. listed maps each listed resource ID to its listed value. A value
// is dropped when the listing reports it, when it has expired, or when its
// resource is no longer listed.
func (ks *keyState) merge(kind policy.EffectKind, listed map[string]string, now time.Time, timeout time.Duration) map[string][]string {
	ks.mu.Lock()
	defer ks.mu.Unlock()
	out := map[string][]string{}
	for id, values := range ks.pending[kind] {
		current, ok := listed[id]
		if !ok {
			delete(ks.pending[kind], id)
			continue
		}
		var kept []pendingValue
		for _, v := range values {
			if v.value == current || now.Sub(v.at) >= timeout {
				continue
			}
			kept = append(kept, v)
			out[id] = append(out[id], v.value)
		}
		if len(kept) == 0 {
			delete(ks.pending[kind], id)
			continue
		}
		ks.pending[kind][id] = kept
	}
	return out
}

// add records a requested value for a resource.
func (ks *keyState) add(kind policy.EffectKind, id, value string, now time.Time) {
	if ks.pending[kind] == nil {
		ks.pending[kind] = map[string][]pendingValue{}
	}
	values := ks.pending[kind][id]
	for i := range values {
		if values[i].value == value {
			values[i].at = now
			return
		}
	}
	ks.pending[kind][id] = append(values, pendingValue{value: value, at: now})
}

// unexpiredFloor returns the Droplet snapshot floor, or 0 once it has expired.
func (ks *keyState) unexpiredFloor(now time.Time) int {
	if now.Before(ks.floorExpires) {
		return ks.floor
	}
	return 0
}

// record applies an effect after the upstream answered with status, or with
// 0 when there was no answer.
func (ks *keyState) record(eff *policy.Effect, status int, snapshots *int, now time.Time, timeout time.Duration) {
	ks.mu.Lock()
	defer ks.mu.Unlock()
	refused := status >= 400 && status < 500
	switch eff.Kind {
	case policy.EffectSnapshotDown:
		if status >= 200 && status < 300 {
			if floor := ks.unexpiredFloor(now); floor > 0 {
				ks.floor = floor - 1
			}
		}
	case policy.EffectSnapshotUp:
		if refused {
			return
		}
		base := ks.unexpiredFloor(now)
		if snapshots != nil {
			base = *snapshots
		}
		ks.floor = base + 1
		ks.floorExpires = now.Add(timeout)
	default:
		if !refused {
			ks.add(eff.Kind, eff.ID, eff.Value, now)
		}
	}
}

func appendUnique(list []string, values ...string) []string {
	for _, v := range values {
		found := false
		for _, have := range list {
			if have == v {
				found = true
				break
			}
		}
		if !found {
			list = append(list, v)
		}
	}
	return list
}

type slugged struct {
	Slug string `json:"slug"`
}

// gather fetches what a request's lookup checks read and merges the key's
// pending changes into it.
func (h *Handler) gather(ctx context.Context, ks *keyState, needs policy.Needs) (*policy.State, error) {
	st := &policy.State{Counts: map[string]int{}}
	token := ks.key.Token
	now := h.Now()
	timeout := h.cfg.PendingTimeout

	if needs.Droplets {
		items, err := h.up.List(ctx, token, "/v2/droplets", "droplets", "id")
		if err != nil {
			return nil, err
		}
		listed := map[string]string{}
		for _, item := range items {
			var d struct {
				SizeSlug string   `json:"size_slug"`
				Size     *slugged `json:"size"`
				Region   *slugged `json:"region"`
			}
			if err := json.Unmarshal(item, &d); err != nil {
				return nil, err
			}
			id, _ := upstream.ItemID(item, "id")
			if d.SizeSlug == "" && d.Size != nil {
				d.SizeSlug = d.Size.Slug
			}
			droplet := policy.Droplet{ID: id, Sizes: []string{d.SizeSlug}}
			if d.Region != nil {
				droplet.Region = d.Region.Slug
			}
			listed[id] = d.SizeSlug
			st.Droplets = append(st.Droplets, droplet)
		}
		pending := ks.merge(policy.EffectDropletSize, listed, now, timeout)
		for i := range st.Droplets {
			st.Droplets[i].Sizes = appendUnique(st.Droplets[i].Sizes, pending[st.Droplets[i].ID]...)
		}
	}

	if needs.Volumes {
		items, err := h.up.List(ctx, token, "/v2/volumes", "volumes", "id")
		if err != nil {
			return nil, err
		}
		listed := map[string]string{}
		for _, item := range items {
			var v struct {
				SizeGigabytes int      `json:"size_gigabytes"`
				Region        *slugged `json:"region"`
			}
			if err := json.Unmarshal(item, &v); err != nil {
				return nil, err
			}
			id, _ := upstream.ItemID(item, "id")
			volume := policy.Volume{ID: id, GBs: []int{v.SizeGigabytes}}
			if v.Region != nil {
				volume.Region = v.Region.Slug
			}
			listed[id] = strconv.Itoa(v.SizeGigabytes)
			st.Volumes = append(st.Volumes, volume)
		}
		pending := ks.merge(policy.EffectVolumeGB, listed, now, timeout)
		for i := range st.Volumes {
			for _, value := range pending[st.Volumes[i].ID] {
				if gb, err := strconv.Atoi(value); err == nil {
					st.Volumes[i].GBs = append(st.Volumes[i].GBs, gb)
				}
			}
		}
	}

	if needs.Prices {
		prices, err := h.prices(ctx, ks, now)
		if err != nil {
			return nil, err
		}
		st.Prices = prices
	}

	for _, name := range needs.Counts {
		total, err := h.up.Total(ctx, token, policy.CountPaths[name])
		if err != nil {
			return nil, err
		}
		if name == policy.CountDropletSnapshots {
			ks.mu.Lock()
			if floor := ks.unexpiredFloor(now); floor > total {
				total = floor
			}
			ks.mu.Unlock()
		}
		st.Counts[name] = total
	}

	if needs.Databases {
		if err := h.gatherDatabases(ctx, ks, st, now); err != nil {
			return nil, err
		}
	}
	if needs.Clusters {
		if err := h.gatherClusters(ctx, ks, st, now); err != nil {
			return nil, err
		}
	}
	return st, nil
}

func (h *Handler) prices(ctx context.Context, ks *keyState, now time.Time) (map[string]float64, error) {
	ks.mu.Lock()
	cached, at := ks.prices, ks.pricesAt
	ks.mu.Unlock()
	if cached != nil && now.Sub(at) < priceTTL {
		return cached, nil
	}
	items, err := h.up.List(ctx, ks.key.Token, "/v2/sizes", "sizes", "slug")
	if err != nil {
		return nil, err
	}
	prices := map[string]float64{}
	for _, item := range items {
		var s struct {
			Slug         string   `json:"slug"`
			PriceMonthly *float64 `json:"price_monthly"`
		}
		if err := json.Unmarshal(item, &s); err != nil {
			return nil, err
		}
		if s.PriceMonthly == nil {
			return nil, fmt.Errorf("size %s has no price_monthly", s.Slug)
		}
		prices[s.Slug] = *s.PriceMonthly
	}
	ks.mu.Lock()
	ks.prices, ks.pricesAt = prices, now
	ks.mu.Unlock()
	return prices, nil
}

func (h *Handler) gatherDatabases(ctx context.Context, ks *keyState, st *policy.State, now time.Time) error {
	items, err := h.up.List(ctx, ks.key.Token, "/v2/databases", "databases", "id")
	if err != nil {
		return err
	}
	listed := map[string]string{}
	regions := map[string]string{}
	for _, item := range items {
		var d struct {
			Engine   string `json:"engine"`
			Size     string `json:"size"`
			Region   string `json:"region"`
			NumNodes int    `json:"num_nodes"`
		}
		if err := json.Unmarshal(item, &d); err != nil {
			return err
		}
		id, _ := upstream.ItemID(item, "id")
		listed[id] = policy.DatabaseValue(d.Size, d.NumNodes)
		regions[id] = d.Region
		st.Databases = append(st.Databases, policy.Database{
			ID: id, Engine: d.Engine, Sizes: []string{d.Size}, Regions: []string{d.Region}, Nodes: d.NumNodes,
		})
	}
	sizes := ks.merge(policy.EffectDatabase, listed, now, h.cfg.PendingTimeout)
	moves := ks.merge(policy.EffectDatabaseRegion, regions, now, h.cfg.PendingTimeout)
	for i := range st.Databases {
		db := &st.Databases[i]
		for _, value := range sizes[db.ID] {
			size, nodes, ok := strings.Cut(value, "|")
			count, err := strconv.Atoi(nodes)
			if !ok || err != nil {
				continue
			}
			db.Sizes = appendUnique(db.Sizes, size)
			if count > db.Nodes {
				db.Nodes = count
			}
		}
		db.Regions = appendUnique(db.Regions, moves[db.ID]...)
	}
	return nil
}

func (h *Handler) gatherClusters(ctx context.Context, ks *keyState, st *policy.State, now time.Time) error {
	items, err := h.up.List(ctx, ks.key.Token, "/v2/kubernetes/clusters", "kubernetes_clusters", "id")
	if err != nil {
		return err
	}
	listed := map[string]string{}
	for _, item := range items {
		var c struct {
			NodePools []struct {
				ID        string `json:"id"`
				Size      string `json:"size"`
				Count     int    `json:"count"`
				AutoScale bool   `json:"auto_scale"`
				MinNodes  int    `json:"min_nodes"`
				MaxNodes  int    `json:"max_nodes"`
				Nodes     []struct {
					DropletID string `json:"droplet_id"`
				} `json:"nodes"`
			} `json:"node_pools"`
		}
		if err := json.Unmarshal(item, &c); err != nil {
			return err
		}
		id, _ := upstream.ItemID(item, "id")
		cluster := policy.Cluster{ID: id}
		for _, p := range c.NodePools {
			if p.ID == "" {
				return fmt.Errorf("a node pool of cluster %s has no id", id)
			}
			pool := policy.Pool{
				ID: p.ID, Size: p.Size, Count: p.Count, AutoScale: p.AutoScale, MinNodes: p.MinNodes, MaxNodes: p.MaxNodes,
			}
			pool.Nodes = policy.PoolNodes(p.AutoScale, p.Count, p.MinNodes, p.MaxNodes)
			for _, n := range p.Nodes {
				if n.DropletID != "" {
					pool.DropletIDs = append(pool.DropletIDs, n.DropletID)
				}
			}
			listed[p.ID] = strconv.Itoa(pool.Nodes)
			cluster.Pools = append(cluster.Pools, pool)
		}
		st.Clusters = append(st.Clusters, cluster)
	}
	pending := ks.merge(policy.EffectPoolNodes, listed, now, h.cfg.PendingTimeout)
	for i := range st.Clusters {
		for j := range st.Clusters[i].Pools {
			pool := &st.Clusters[i].Pools[j]
			for _, value := range pending[pool.ID] {
				if nodes, err := strconv.Atoi(value); err == nil && nodes > pool.Nodes {
					pool.Nodes = nodes
				}
			}
		}
	}
	return nil
}
