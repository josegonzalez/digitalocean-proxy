// Package config loads and validates the digitalocean-proxy YAML configuration.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"time"

	"gopkg.in/yaml.v3"
)

// Defaults for optional top-level fields.
const (
	DefaultUpstream       = "https://api.digitalocean.com"
	DefaultVolumePrice    = 0.10
	DefaultPendingTimeout = time.Hour
)

// Config is the whole digitalocean-proxy configuration.
type Config struct {
	Upstream            string   `yaml:"upstream"`
	VolumePricePerGBUSD *float64 `yaml:"volume_price_per_gb_usd"`
	PendingTimeoutRaw   *string  `yaml:"pending_timeout"`
	Keys                []*Key   `yaml:"keys"`

	// UpstreamURL, VolumePrice and PendingTimeout are the resolved values.
	UpstreamURL    *url.URL      `yaml:"-"`
	VolumePrice    float64       `yaml:"-"`
	PendingTimeout time.Duration `yaml:"-"`
}

// Key is one agent key with its real token and its policy.
type Key struct {
	Name             string   `yaml:"name"`
	KeyEnv           string   `yaml:"key_env"`
	TokenEnv         string   `yaml:"token_env"`
	Audit            bool     `yaml:"audit"`
	BudgetMonthlyUSD *float64 `yaml:"budget_monthly_usd"`

	Droplets      *Droplets      `yaml:"droplets"`
	Volumes       *Volumes       `yaml:"volumes"`
	Firewalls     *Count         `yaml:"firewalls"`
	VPCs          *RegionCount   `yaml:"vpcs"`
	Domains       *Domains       `yaml:"domains"`
	ReservedIPs   *RegionCount   `yaml:"reserved_ips"`
	SSHKeys       *Access        `yaml:"ssh_keys"`
	Tags          *Access        `yaml:"tags"`
	LoadBalancers *LoadBalancers `yaml:"load_balancers"`
	Projects      *Count         `yaml:"projects"`
	Snapshots     *Snapshots     `yaml:"snapshots"`
	Databases     *Databases     `yaml:"databases"`
	Kubernetes    *Kubernetes    `yaml:"kubernetes"`

	// KeyValue is what the agent sends as its token, Token the real one.
	KeyValue string `yaml:"-"`
	Token    string `yaml:"-"`
}

// Droplets limits Droplets per size.
type Droplets struct {
	Max     *int                    `yaml:"max"`
	Regions []string                `yaml:"regions"`
	Images  []string                `yaml:"images"`
	Backups bool                    `yaml:"backups"`
	Sizes   map[string]*DropletSize `yaml:"sizes"`
}

// DropletSize is the limit for one Droplet size.
type DropletSize struct {
	Max     *int     `yaml:"max"`
	Regions []string `yaml:"regions"`
	Images  []string `yaml:"images"`
}

// Volumes limits volumes by size class and by region.
type Volumes struct {
	Max          *int                    `yaml:"max"`
	Regions      []string                `yaml:"regions"`
	Classes      []*VolumeClass          `yaml:"classes"`
	RegionLimits map[string]*RegionLimit `yaml:"region_limits"`
}

// VolumeClass is one size class. Classes are sorted by MaxSizeGB after load.
type VolumeClass struct {
	MaxSizeGB *int     `yaml:"max_size_gb"`
	Max       *int     `yaml:"max"`
	Regions   []string `yaml:"regions"`
}

// RegionLimit caps the total volume size in one region.
type RegionLimit struct {
	MaxTotalGB *int `yaml:"max_total_gb"`
}

// Count is a section limited only by a count.
type Count struct {
	Max *int `yaml:"max"`
}

// RegionCount is a section limited by a count and a region allowlist.
type RegionCount struct {
	Max     *int     `yaml:"max"`
	Regions []string `yaml:"regions"`
}

// Domains limits domains by count, by name, or both.
type Domains struct {
	Max   *int     `yaml:"max"`
	Names []string `yaml:"names"`
}

// Access is a section that is either read-only or writable.
type Access struct {
	Access string `yaml:"access"`
}

// LoadBalancers limits load balancers.
type LoadBalancers struct {
	Max         *int     `yaml:"max"`
	MaxSizeUnit *int     `yaml:"max_size_unit"`
	Regions     []string `yaml:"regions"`
	Types       []string `yaml:"types"`
}

// Snapshots limits Droplet and volume snapshots.
type Snapshots struct {
	MaxDroplet *int `yaml:"max_droplet"`
	MaxVolume  *int `yaml:"max_volume"`
}

// Databases limits managed database clusters by node size.
type Databases struct {
	Max           *int                     `yaml:"max"`
	Engines       []string                 `yaml:"engines"`
	Regions       []string                 `yaml:"regions"`
	MaxStorageMiB *int                     `yaml:"max_storage_mib"`
	Sizes         map[string]*DatabaseSize `yaml:"sizes"`
}

// DatabaseSize is the limit for one database node size.
type DatabaseSize struct {
	Max     *int     `yaml:"max"`
	Engines []string `yaml:"engines"`
	Regions []string `yaml:"regions"`
}

// Kubernetes limits clusters and nodes per size.
type Kubernetes struct {
	Max       *int                 `yaml:"max"`
	Regions   []string             `yaml:"regions"`
	HA        bool                 `yaml:"ha"`
	NodeSizes map[string]*NodeSize `yaml:"node_sizes"`
}

// NodeSize is the limit for one Kubernetes node size.
type NodeSize struct {
	Max *int `yaml:"max"`
}

// Load parses and validates data. getenv resolves key_env and token_env.
func Load(data []byte, getenv func(string) string) (*Config, error) {
	cfg := &Config{}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(cfg); err != nil {
		return nil, fmt.Errorf("parsing config: %w", err)
	}
	if err := cfg.validate(getenv); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) validate(getenv func(string) string) error {
	if c.Upstream == "" {
		c.Upstream = DefaultUpstream
	}
	u, err := url.Parse(c.Upstream)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("upstream %q is not a valid URL", c.Upstream)
	}
	c.UpstreamURL = u

	c.VolumePrice = DefaultVolumePrice
	if c.VolumePricePerGBUSD != nil {
		if *c.VolumePricePerGBUSD <= 0 {
			return errors.New("volume_price_per_gb_usd must be greater than 0")
		}
		c.VolumePrice = *c.VolumePricePerGBUSD
	}

	c.PendingTimeout = DefaultPendingTimeout
	if c.PendingTimeoutRaw != nil {
		d, err := time.ParseDuration(*c.PendingTimeoutRaw)
		if err != nil || d <= 0 {
			return fmt.Errorf("pending_timeout %q must be a positive duration", *c.PendingTimeoutRaw)
		}
		c.PendingTimeout = d
	}

	if len(c.Keys) == 0 {
		return errors.New("keys must list at least one key")
	}
	names := map[string]bool{}
	keyValues := map[string]string{}
	tokens := map[string]string{}
	for i, k := range c.Keys {
		if k == nil || k.Name == "" {
			return fmt.Errorf("keys[%d]: name is required", i)
		}
		if names[k.Name] {
			return fmt.Errorf("key %q: duplicate name", k.Name)
		}
		names[k.Name] = true
		if k.KeyEnv == "" || k.TokenEnv == "" {
			return fmt.Errorf("key %q: key_env and token_env are required", k.Name)
		}
		k.KeyValue = getenv(k.KeyEnv)
		if k.KeyValue == "" {
			return fmt.Errorf("key %q: environment variable %s is missing or empty", k.Name, k.KeyEnv)
		}
		k.Token = getenv(k.TokenEnv)
		if k.Token == "" {
			return fmt.Errorf("key %q: environment variable %s is missing or empty", k.Name, k.TokenEnv)
		}
		if other, ok := keyValues[k.KeyValue]; ok {
			return fmt.Errorf("key %q: same key value as key %q", k.Name, other)
		}
		keyValues[k.KeyValue] = k.Name
		if other, ok := tokens[k.Token]; ok {
			return fmt.Errorf("key %q: same token as key %q, each key needs its own team", k.Name, other)
		}
		tokens[k.Token] = k.Name
		if err := k.validate(); err != nil {
			return fmt.Errorf("key %q: %w", k.Name, err)
		}
	}
	return nil
}

func (k *Key) validate() error {
	if k.BudgetMonthlyUSD != nil && *k.BudgetMonthlyUSD <= 0 {
		return errors.New("budget_monthly_usd must be greater than 0")
	}
	checks := []func() error{
		k.validateDroplets, k.validateVolumes, k.validateSimple,
		k.validateLoadBalancers, k.validateDatabases, k.validateKubernetes,
	}
	for _, check := range checks {
		if err := check(); err != nil {
			return err
		}
	}
	return nil
}

// optMax checks an optional count that may be zero.
func optMax(name string, v *int) error {
	if v != nil && *v < 0 {
		return fmt.Errorf("%s must not be negative", name)
	}
	return nil
}

// reqMax checks a required count that may be zero.
func reqMax(name string, v *int) error {
	if v == nil {
		return fmt.Errorf("%s is required", name)
	}
	return optMax(name, v)
}

// entryMax checks the required max of a per-size or per-class entry.
func entryMax(name string, v *int) error {
	if v == nil {
		return fmt.Errorf("%s is required", name)
	}
	if *v < 1 {
		return fmt.Errorf("%s must be at least 1", name)
	}
	return nil
}

// optList rejects a list that is present but empty.
func optList(name string, v []string) error {
	if v != nil && len(v) == 0 {
		return fmt.Errorf("%s must not be empty", name)
	}
	return nil
}

// reqList rejects a list that is absent or empty.
func reqList(name string, v []string) error {
	if len(v) == 0 {
		return fmt.Errorf("%s is required and must not be empty", name)
	}
	return nil
}

// inherit returns own when set, the section default otherwise.
func inherit(name string, own, def []string) ([]string, error) {
	if err := optList(name, own); err != nil {
		return nil, err
	}
	if own != nil {
		return own, nil
	}
	if def == nil {
		return nil, fmt.Errorf("%s is not set and the section has no default", name)
	}
	return def, nil
}

func (k *Key) validateDroplets() error {
	d := k.Droplets
	if d == nil {
		return nil
	}
	if err := errors.Join(optMax("droplets.max", d.Max), optList("droplets.regions", d.Regions), optList("droplets.images", d.Images)); err != nil {
		return err
	}
	if len(d.Sizes) == 0 {
		return errors.New("droplets.sizes is required and must not be empty")
	}
	for name, s := range d.Sizes {
		p := "droplets.sizes." + name
		if s == nil {
			return fmt.Errorf("%s.max is required", p)
		}
		if err := entryMax(p+".max", s.Max); err != nil {
			return err
		}
		var err error
		if s.Regions, err = inherit(p+".regions", s.Regions, d.Regions); err != nil {
			return err
		}
		if s.Images, err = inherit(p+".images", s.Images, d.Images); err != nil {
			return err
		}
	}
	return nil
}

func (k *Key) validateVolumes() error {
	v := k.Volumes
	if v == nil {
		return nil
	}
	if err := errors.Join(optMax("volumes.max", v.Max), optList("volumes.regions", v.Regions)); err != nil {
		return err
	}
	if len(v.Classes) == 0 {
		return errors.New("volumes.classes is required and must not be empty")
	}
	seen := map[int]bool{}
	for i, c := range v.Classes {
		p := fmt.Sprintf("volumes.classes[%d]", i)
		if c == nil {
			return fmt.Errorf("%s.max_size_gb is required", p)
		}
		if err := errors.Join(entryMax(p+".max_size_gb", c.MaxSizeGB), entryMax(p+".max", c.Max)); err != nil {
			return err
		}
		if seen[*c.MaxSizeGB] {
			return fmt.Errorf("%s: max_size_gb %d is used by another class", p, *c.MaxSizeGB)
		}
		seen[*c.MaxSizeGB] = true
		var err error
		if c.Regions, err = inherit(p+".regions", c.Regions, v.Regions); err != nil {
			return err
		}
	}
	sort.Slice(v.Classes, func(a, b int) bool { return *v.Classes[a].MaxSizeGB < *v.Classes[b].MaxSizeGB })
	if v.RegionLimits != nil && len(v.RegionLimits) == 0 {
		return errors.New("volumes.region_limits must not be empty")
	}
	for region, l := range v.RegionLimits {
		p := "volumes.region_limits." + region + ".max_total_gb"
		if l == nil {
			return fmt.Errorf("%s is required", p)
		}
		if err := reqMax(p, l.MaxTotalGB); err != nil {
			return err
		}
	}
	return nil
}

func (k *Key) validateSimple() error {
	if k.Firewalls != nil {
		if err := reqMax("firewalls.max", k.Firewalls.Max); err != nil {
			return err
		}
	}
	if k.Projects != nil {
		if err := reqMax("projects.max", k.Projects.Max); err != nil {
			return err
		}
	}
	for name, s := range map[string]*RegionCount{"vpcs": k.VPCs, "reserved_ips": k.ReservedIPs} {
		if s == nil {
			continue
		}
		if err := errors.Join(reqMax(name+".max", s.Max), reqList(name+".regions", s.Regions)); err != nil {
			return err
		}
	}
	if d := k.Domains; d != nil {
		if d.Max == nil && d.Names == nil {
			return errors.New("domains needs at least one of max and names")
		}
		if err := errors.Join(optMax("domains.max", d.Max), optList("domains.names", d.Names)); err != nil {
			return err
		}
	}
	for name, s := range map[string]*Access{"ssh_keys": k.SSHKeys, "tags": k.Tags} {
		if s != nil && s.Access != "read" && s.Access != "write" {
			return fmt.Errorf("%s.access must be read or write", name)
		}
	}
	if s := k.Snapshots; s != nil {
		if err := errors.Join(reqMax("snapshots.max_droplet", s.MaxDroplet), reqMax("snapshots.max_volume", s.MaxVolume)); err != nil {
			return err
		}
	}
	return nil
}

func (k *Key) validateLoadBalancers() error {
	l := k.LoadBalancers
	if l == nil {
		return nil
	}
	if err := errors.Join(
		reqMax("load_balancers.max", l.Max),
		entryMax("load_balancers.max_size_unit", l.MaxSizeUnit),
		reqList("load_balancers.regions", l.Regions),
		reqList("load_balancers.types", l.Types),
	); err != nil {
		return err
	}
	for _, t := range l.Types {
		if t != "REGIONAL" && t != "REGIONAL_NETWORK" && t != "GLOBAL" {
			return fmt.Errorf("load_balancers.types: %q is not REGIONAL, REGIONAL_NETWORK or GLOBAL", t)
		}
	}
	return nil
}

func (k *Key) validateDatabases() error {
	d := k.Databases
	if d == nil {
		return nil
	}
	if err := errors.Join(
		optMax("databases.max", d.Max),
		optMax("databases.max_storage_mib", d.MaxStorageMiB),
		optList("databases.engines", d.Engines),
		optList("databases.regions", d.Regions),
	); err != nil {
		return err
	}
	if len(d.Sizes) == 0 {
		return errors.New("databases.sizes is required and must not be empty")
	}
	for name, s := range d.Sizes {
		p := "databases.sizes." + name
		if s == nil {
			return fmt.Errorf("%s.max is required", p)
		}
		if err := entryMax(p+".max", s.Max); err != nil {
			return err
		}
		var err error
		if s.Engines, err = inherit(p+".engines", s.Engines, d.Engines); err != nil {
			return err
		}
		if s.Regions, err = inherit(p+".regions", s.Regions, d.Regions); err != nil {
			return err
		}
	}
	return nil
}

func (k *Key) validateKubernetes() error {
	c := k.Kubernetes
	if c == nil {
		return nil
	}
	if err := errors.Join(reqMax("kubernetes.max", c.Max), reqList("kubernetes.regions", c.Regions)); err != nil {
		return err
	}
	if len(c.NodeSizes) == 0 {
		return errors.New("kubernetes.node_sizes is required and must not be empty")
	}
	for name, s := range c.NodeSizes {
		p := "kubernetes.node_sizes." + name + ".max"
		if s == nil {
			return fmt.Errorf("%s is required", p)
		}
		if err := entryMax(p, s.Max); err != nil {
			return err
		}
	}
	return nil
}
