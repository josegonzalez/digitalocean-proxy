// Package config loads and validates the digitalocean-proxy YAML configuration.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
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

// The jsonschema and jsonschema_description tags below are the source of the
// JSON schema, which checks the shape of a config: types, unknown and
// required fields, minimums, empty lists and maps, and allowed values. Rules
// a schema can't express are in check.

// Config is the whole digitalocean-proxy configuration.
type Config struct {
	Upstream            string   `yaml:"upstream" jsonschema_description:"The DigitalOcean API the proxy forwards to. The default is https://api.digitalocean.com."`
	VolumePricePerGBUSD *float64 `yaml:"volume_price_per_gb_usd" jsonschema:"exclusiveMinimum=0" jsonschema_description:"The monthly price of a volume per GB, only used by budgets. The default is 0.10."`
	PendingTimeoutRaw   *string  `yaml:"pending_timeout" jsonschema_description:"How long a forwarded change is remembered while DigitalOcean still lists the old value. A positive duration such as 1h, which is the default."`
	Keys                []*Key   `yaml:"keys" jsonschema:"required,minItems=1" jsonschema_description:"The agent keys. Each key maps an agent to its own DigitalOcean team."`

	// UpstreamURL, VolumePrice and PendingTimeout are the resolved values.
	UpstreamURL    *url.URL      `yaml:"-"`
	VolumePrice    float64       `yaml:"-"`
	PendingTimeout time.Duration `yaml:"-"`
}

// Key is one agent key with its real token and its policy.
type Key struct {
	Name             string   `yaml:"name" jsonschema:"required,minLength=1" jsonschema_description:"Used in logs. Must be unique."`
	KeyEnv           string   `yaml:"key_env" jsonschema:"required,minLength=1" jsonschema_description:"The environment variable holding the value the agent sends as its API token."`
	TokenEnv         string   `yaml:"token_env" jsonschema:"required,minLength=1" jsonschema_description:"The environment variable holding the real DigitalOcean token for this key's team."`
	Audit            bool     `yaml:"audit" jsonschema_description:"Logs what would have been rejected as would_reject and forwards the request anyway. The default is false."`
	BudgetMonthlyUSD *float64 `yaml:"budget_monthly_usd" jsonschema:"exclusiveMinimum=0" jsonschema_description:"Caps an estimate of the team's monthly run rate for Droplets, Kubernetes nodes and volumes."`

	Droplets      *Droplets      `yaml:"droplets" jsonschema_description:"Limits Droplets per size. Droplets are blocked when absent, reads included."`
	Volumes       *Volumes       `yaml:"volumes" jsonschema_description:"Limits volumes by size class and by region. Volumes are blocked when absent, reads included."`
	Firewalls     *Count         `yaml:"firewalls" jsonschema_description:"Caps firewalls. Firewalls are blocked when absent, reads included."`
	VPCs          *RegionCount   `yaml:"vpcs" jsonschema_description:"Caps VPCs, including the default VPC DigitalOcean creates per region. VPCs are blocked when absent, reads included."`
	Domains       *Domains       `yaml:"domains" jsonschema_description:"Limits domains by count, by name, or both. Domains are blocked when absent, reads included."`
	ReservedIPs   *RegionCount   `yaml:"reserved_ips" jsonschema_description:"Caps reserved IPs, also under their old name, floating IPs. Reserved IPs are blocked when absent, reads included."`
	SSHKeys       *Access        `yaml:"ssh_keys" jsonschema_description:"Access to SSH keys. SSH keys are blocked when absent, reads included."`
	Tags          *Access        `yaml:"tags" jsonschema_description:"Access to tags. Tags are blocked when absent, reads included."`
	LoadBalancers *LoadBalancers `yaml:"load_balancers" jsonschema_description:"Limits load balancers, and allows reading certificates. Load balancers are blocked when absent, reads included."`
	Projects      *Count         `yaml:"projects" jsonschema_description:"Caps projects, including the team's default project. Projects are blocked when absent, reads included."`
	Snapshots     *Snapshots     `yaml:"snapshots" jsonschema_description:"Caps Droplet and volume snapshots. Snapshots are blocked when absent, reads included."`
	Databases     *Databases     `yaml:"databases" jsonschema_description:"Limits managed database clusters by node size. Databases are blocked when absent, reads included."`
	Kubernetes    *Kubernetes    `yaml:"kubernetes" jsonschema_description:"Limits Kubernetes clusters and nodes per size. Kubernetes is blocked when absent, reads included."`

	// KeyValue is what the agent sends as its token, Token the real one.
	KeyValue string `yaml:"-"`
	Token    string `yaml:"-"`
}

// Droplets limits Droplets per size.
type Droplets struct {
	Max     *int                    `yaml:"max" jsonschema:"minimum=0" jsonschema_description:"Caps all Droplets, including ones whose size is not listed."`
	Regions []string                `yaml:"regions" jsonschema:"minItems=1" jsonschema_description:"The default regions for the sizes."`
	Images  []string                `yaml:"images" jsonschema:"minItems=1" jsonschema_description:"The default images for the sizes."`
	Backups bool                    `yaml:"backups" jsonschema_description:"Allows backups, backup_policy and the backup actions, for all sizes. The default is false."`
	Sizes   map[string]*DropletSize `yaml:"sizes" jsonschema:"required" jsonschema_description:"The allowed sizes, by size slug. A size that is not listed is not allowed."`
}

// DropletSize is the limit for one Droplet size.
type DropletSize struct {
	Max     *int     `yaml:"max" jsonschema:"required,minimum=1" jsonschema_description:"Caps how many Droplets of this size exist."`
	Regions []string `yaml:"regions" jsonschema:"minItems=1" jsonschema_description:"The regions this size can be created in. Uses droplets.regions when absent."`
	Images  []string `yaml:"images" jsonschema:"minItems=1" jsonschema_description:"The images this size can be created or rebuilt with. Uses droplets.images when absent."`
}

// Volumes limits volumes by size class and by region.
type Volumes struct {
	Max          *int                    `yaml:"max" jsonschema:"minimum=0" jsonschema_description:"Caps all volumes."`
	Regions      []string                `yaml:"regions" jsonschema:"minItems=1" jsonschema_description:"The default regions for the classes."`
	Classes      []*VolumeClass          `yaml:"classes" jsonschema:"required,minItems=1" jsonschema_description:"The size classes. A volume counts in the class with the smallest max_size_gb that is at least its size."`
	RegionLimits map[string]*RegionLimit `yaml:"region_limits" jsonschema_description:"Caps on the total size of volumes, by region."`
}

// VolumeClass is one size class. Classes are sorted by MaxSizeGB after load.
type VolumeClass struct {
	MaxSizeGB *int     `yaml:"max_size_gb" jsonschema:"required,minimum=1" jsonschema_description:"The largest volume size in this class, in GB."`
	Max       *int     `yaml:"max" jsonschema:"required,minimum=1" jsonschema_description:"Caps the volumes in this class."`
	Regions   []string `yaml:"regions" jsonschema:"minItems=1" jsonschema_description:"The regions this class can be created in. Uses volumes.regions when absent."`
}

// RegionLimit caps the total volume size in one region.
type RegionLimit struct {
	MaxTotalGB *int `yaml:"max_total_gb" jsonschema:"required,minimum=0" jsonschema_description:"Caps the total size of volumes in this region, in GB."`
}

// Count is a section limited only by a count.
type Count struct {
	Max *int `yaml:"max" jsonschema:"required,minimum=0" jsonschema_description:"The cap. 0 allows reads and deletes but no creates."`
}

// RegionCount is a section limited by a count and a region allowlist.
type RegionCount struct {
	Max     *int     `yaml:"max" jsonschema:"required,minimum=0" jsonschema_description:"The cap. 0 allows reads and deletes but no creates."`
	Regions []string `yaml:"regions" jsonschema:"required,minItems=1" jsonschema_description:"The region allowlist."`
}

// Domains limits domains by count, by name, or both.
type Domains struct {
	Max   *int     `yaml:"max" jsonschema:"minimum=0" jsonschema_description:"Caps domains. 0 allows reads and deletes but no creates."`
	Names []string `yaml:"names" jsonschema:"minItems=1" jsonschema_description:"The allowlist for creating domains and for every path that names a domain, records included."`
}

// Access is a section that is either read-only or writable.
type Access struct {
	Access string `yaml:"access" jsonschema:"required,enum=read,enum=write" jsonschema_description:"read allows reads. write also allows create, update and delete."`
}

// LoadBalancers limits load balancers.
type LoadBalancers struct {
	Max         *int     `yaml:"max" jsonschema:"required,minimum=0" jsonschema_description:"Caps load balancers. 0 allows reads and deletes but no creates."`
	MaxSizeUnit *int     `yaml:"max_size_unit" jsonschema:"required,minimum=1" jsonschema_description:"Caps the size. The old size names count as lb-small 1, lb-medium 3 and lb-large 6."`
	Regions     []string `yaml:"regions" jsonschema:"required,minItems=1" jsonschema_description:"The region allowlist."`
	Types       []string `yaml:"types" jsonschema:"required,minItems=1,enum=REGIONAL,enum=REGIONAL_NETWORK,enum=GLOBAL" jsonschema_description:"The type allowlist."`
}

// Snapshots limits Droplet and volume snapshots.
type Snapshots struct {
	MaxDroplet *int `yaml:"max_droplet" jsonschema:"required,minimum=0" jsonschema_description:"Caps Droplet snapshots."`
	MaxVolume  *int `yaml:"max_volume" jsonschema:"required,minimum=0" jsonschema_description:"Caps volume snapshots."`
}

// Databases limits managed database clusters by node size.
type Databases struct {
	Max           *int                     `yaml:"max" jsonschema:"minimum=0" jsonschema_description:"Caps clusters."`
	Engines       []string                 `yaml:"engines" jsonschema:"minItems=1" jsonschema_description:"The default engines for the sizes."`
	Regions       []string                 `yaml:"regions" jsonschema:"minItems=1" jsonschema_description:"The default regions for the sizes."`
	MaxStorageMiB *int                     `yaml:"max_storage_mib" jsonschema:"minimum=0" jsonschema_description:"The largest storage_size_mib allowed. storage_size_mib is not allowed when absent."`
	Sizes         map[string]*DatabaseSize `yaml:"sizes" jsonschema:"required" jsonschema_description:"The allowed node sizes, by size slug. A size that is not listed is not allowed."`
}

// DatabaseSize is the limit for one database node size.
type DatabaseSize struct {
	Max     *int     `yaml:"max" jsonschema:"required,minimum=1" jsonschema_description:"Caps the nodes of this size across clusters."`
	Engines []string `yaml:"engines" jsonschema:"minItems=1" jsonschema_description:"The engines this size can be created with. Uses databases.engines when absent."`
	Regions []string `yaml:"regions" jsonschema:"minItems=1" jsonschema_description:"The regions this size can be created in. Uses databases.regions when absent."`
}

// Kubernetes limits clusters and nodes per size.
type Kubernetes struct {
	Max       *int                 `yaml:"max" jsonschema:"required,minimum=0" jsonschema_description:"Caps clusters. 0 allows reads and deletes but no creates."`
	Regions   []string             `yaml:"regions" jsonschema:"required,minItems=1" jsonschema_description:"The region allowlist."`
	HA        bool                 `yaml:"ha" jsonschema_description:"Allows highly available control planes. Unless true, a cluster create must say ha: false. The default is false."`
	NodeSizes map[string]*NodeSize `yaml:"node_sizes" jsonschema:"required" jsonschema_description:"The allowed node sizes, by size slug."`
}

// NodeSize is the limit for one Kubernetes node size.
type NodeSize struct {
	Max *int `yaml:"max" jsonschema:"required,minimum=1" jsonschema_description:"Caps the nodes of this size across pools and clusters."`
}

// Load parses and validates data, then resolves key_env and token_env with
// getenv. It is Parse followed by ResolveEnv.
func Load(data []byte, getenv func(string) string) (*Config, error) {
	cfg, err := Parse(data)
	if err != nil {
		return nil, err
	}
	if err := cfg.ResolveEnv(getenv); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Parse parses and validates data without reading any environment variable.
// The config is checked against the JSON schema first, then against the
// rules a schema can't express. When the config is not valid the error is a
// Problems holding every problem found.
func Parse(data []byte) (*Config, error) {
	var doc any
	if err := yaml.NewDecoder(bytes.NewReader(data)).Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return nil, Problems{{Message: fmt.Sprintf("parsing config: %v", err)}}
	}
	p := &problems{}
	if err := checkSchema(doc, p); err != nil {
		return nil, err
	}
	if err := p.err(); err != nil {
		return nil, err
	}

	cfg := &Config{}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(cfg); err != nil {
		return nil, Problems{{Message: fmt.Sprintf("parsing config: %v", err)}}
	}
	cfg.check(p)
	if err := p.err(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ResolveEnv reads the environment variables named by each key's key_env and
// token_env with getenv. A missing or empty variable, and two keys sharing a
// key value or a token, are problems.
func (c *Config) ResolveEnv(getenv func(string) string) error {
	p := &problems{}
	keyValues := map[string]string{}
	tokens := map[string]string{}
	for i, k := range c.Keys {
		path := fmt.Sprintf("keys[%d]", i)
		k.KeyValue = getenv(k.KeyEnv)
		switch other, seen := keyValues[k.KeyValue]; {
		case k.KeyValue == "":
			p.add(path+".key_env", fmt.Sprintf("environment variable %s is missing or empty", k.KeyEnv))
		case seen:
			p.add(path+".key_env", fmt.Sprintf("same key value as key %q", other))
		default:
			keyValues[k.KeyValue] = k.Name
		}
		k.Token = getenv(k.TokenEnv)
		switch other, seen := tokens[k.Token]; {
		case k.Token == "":
			p.add(path+".token_env", fmt.Sprintf("environment variable %s is missing or empty", k.TokenEnv))
		case seen:
			p.add(path+".token_env", fmt.Sprintf("same token as key %q, each key needs its own team", other))
		default:
			tokens[k.Token] = k.Name
		}
	}
	return p.err()
}

// check applies the defaults and the rules the schema can't express. It
// runs on a config that passed the schema, so required fields are set.
func (c *Config) check(p *problems) {
	if c.Upstream == "" {
		c.Upstream = DefaultUpstream
	}
	u, err := url.Parse(c.Upstream)
	if err != nil || u.Scheme == "" || u.Host == "" {
		p.add("upstream", fmt.Sprintf("%q is not a valid URL", c.Upstream))
	}
	c.UpstreamURL = u

	c.VolumePrice = DefaultVolumePrice
	if c.VolumePricePerGBUSD != nil {
		c.VolumePrice = *c.VolumePricePerGBUSD
	}

	c.PendingTimeout = DefaultPendingTimeout
	if c.PendingTimeoutRaw != nil {
		d, err := time.ParseDuration(*c.PendingTimeoutRaw)
		if err != nil || d <= 0 {
			p.add("pending_timeout", fmt.Sprintf("%q must be a positive duration", *c.PendingTimeoutRaw))
		}
		c.PendingTimeout = d
	}

	names := map[string]bool{}
	for i, k := range c.Keys {
		path := fmt.Sprintf("keys[%d]", i)
		if names[k.Name] {
			p.add(path+".name", fmt.Sprintf("duplicate name %q", k.Name))
		}
		names[k.Name] = true
		k.checkDroplets(path+".droplets", p)
		k.checkVolumes(path+".volumes", p)
		k.checkDatabases(path+".databases", p)
	}
}

// inherit returns own when set, the section default otherwise. Neither
// being set is a problem.
func inherit(p *problems, path, section string, own, def []string) []string {
	if own != nil {
		return own
	}
	if def == nil {
		p.add(path, fmt.Sprintf("is not set and %s has no default", section))
	}
	return def
}

func (k *Key) checkDroplets(path string, p *problems) {
	d := k.Droplets
	if d == nil {
		return
	}
	for name, s := range d.Sizes {
		size := path + ".sizes." + name
		s.Regions = inherit(p, size+".regions", "droplets.regions", s.Regions, d.Regions)
		s.Images = inherit(p, size+".images", "droplets.images", s.Images, d.Images)
	}
}

func (k *Key) checkVolumes(path string, p *problems) {
	v := k.Volumes
	if v == nil {
		return
	}
	seen := map[int]bool{}
	for i, c := range v.Classes {
		class := fmt.Sprintf("%s.classes[%d]", path, i)
		if seen[*c.MaxSizeGB] {
			p.add(class+".max_size_gb", fmt.Sprintf("%d is used by another class", *c.MaxSizeGB))
		}
		seen[*c.MaxSizeGB] = true
		c.Regions = inherit(p, class+".regions", "volumes.regions", c.Regions, v.Regions)
	}
	sort.Slice(v.Classes, func(a, b int) bool { return *v.Classes[a].MaxSizeGB < *v.Classes[b].MaxSizeGB })
}

func (k *Key) checkDatabases(path string, p *problems) {
	d := k.Databases
	if d == nil {
		return
	}
	for name, s := range d.Sizes {
		size := path + ".sizes." + name
		s.Engines = inherit(p, size+".engines", "databases.engines", s.Engines, d.Engines)
		s.Regions = inherit(p, size+".regions", "databases.regions", s.Regions, d.Regions)
	}
}
