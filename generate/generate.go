package generate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/josegonzalez/digitalocean-proxy/config"
	"github.com/josegonzalez/digitalocean-proxy/upstream"
)

// DefaultTimeout is how long one lookup of DigitalOcean's lists may take.
const DefaultTimeout = 30 * time.Second

// schemaComment is the first line of a new config. Editors that use
// yaml-language-server read the schema from it.
const schemaComment = "# yaml-language-server: $schema=" + config.SchemaURL + "\n"

// Options is what a run of the generator needs.
type Options struct {
	// UI asks the questions.
	UI Asker

	// Existing is the config to add keys to. Nil starts a new config.
	Existing []byte

	// Getenv reads the environment. A key's token_env that is set turns
	// on lookups of DigitalOcean's lists. Nil reads nothing.
	Getenv func(string) string

	// HTTP is the client lookups use. Nil uses http.DefaultClient.
	HTTP *http.Client

	// Timeout caps each lookup. Zero uses DefaultTimeout.
	Timeout time.Duration
}

// Key names a generated key and the environment variables it reads.
type Key struct {
	Name     string
	KeyEnv   string
	TokenEnv string
}

// Result is a generated config.
type Result struct {
	// YAML is the config to write.
	YAML []byte

	// Config is YAML parsed and validated.
	Config *config.Config

	// Keys are the keys this run added, in order.
	Keys []Key
}

// parse is the final check of a generated config. Tests replace it.
var parse = config.Parse

type generator struct {
	p    *prompter
	opts Options

	// upstream is where lookups go.
	upstream string

	// cat is the catalog of the key being asked about, and catalogs the
	// ones already fetched, by token.
	cat      *Catalog
	catalogs map[string]*Catalog

	// names, keyEnvs and tokenEnvs are the ones taken, by existing keys
	// and by the keys of this run.
	names, keyEnvs, tokenEnvs map[string]bool
}

// Run asks for a config, or for keys to add to an existing one. The result
// has passed config.Parse. When it does not, the error is the config.Problems
// found and nothing should be written.
func Run(ctx context.Context, opts Options) (*Result, error) {
	if opts.Timeout == 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.Getenv == nil {
		opts.Getenv = func(string) string { return "" }
	}
	g := &generator{
		p:         &prompter{ui: opts.UI},
		opts:      opts,
		upstream:  config.DefaultUpstream,
		catalogs:  map[string]*Catalog{},
		names:     map[string]bool{},
		keyEnvs:   map[string]bool{},
		tokenEnvs: map[string]bool{},
	}

	doc, keys, err := g.document()
	if err != nil {
		return nil, err
	}
	result := &Result{}
	for {
		key, node, err := g.key(ctx)
		if err != nil {
			return nil, err
		}
		keys.Content = append(keys.Content, node)
		result.Keys = append(result.Keys, key)
		more, err := g.p.yesNo("Add another key?", false)
		if err != nil {
			return nil, err
		}
		if !more {
			break
		}
	}

	body, err := encode(doc)
	if err != nil {
		return nil, fmt.Errorf("writing the config as YAML: %w", err)
	}
	switch {
	case opts.Existing == nil:
		result.YAML = append([]byte(schemaComment), body...)
	case bytes.HasPrefix(opts.Existing, []byte("---")):
		// The encoder leaves the document start out.
		result.YAML = append([]byte("---\n"), body...)
	default:
		result.YAML = body
	}
	result.Config, err = parse(result.YAML)
	if err != nil {
		return nil, err
	}
	return result, nil
}

// document returns the document to write and its keys list. For a new
// config it asks for the top-level settings.
func (g *generator) document() (doc, keys *yaml.Node, err error) {
	if g.opts.Existing != nil {
		cfg, err := config.Parse(g.opts.Existing)
		if err != nil {
			return nil, nil, err
		}
		doc = &yaml.Node{}
		if err := yaml.Unmarshal(g.opts.Existing, doc); err != nil {
			return nil, nil, fmt.Errorf("parsing config: %w", err)
		}
		if len(doc.Content) == 1 {
			keys = field(doc.Content[0], "keys")
		}
		if keys == nil || keys.Kind != yaml.SequenceNode {
			return nil, nil, errors.New("the config has no keys list to add to")
		}
		g.upstream = cfg.Upstream
		for _, k := range cfg.Keys {
			g.names[k.Name], g.keyEnvs[k.KeyEnv], g.tokenEnvs[k.TokenEnv] = true, true, true
		}
		return doc, keys, nil
	}

	root := newMap(false)
	upstreamURL, err := g.p.text("Upstream API to forward to (empty for "+config.DefaultUpstream+")", "", true, checkURL, nil)
	if err != nil {
		return nil, nil, err
	}
	if upstreamURL != "" {
		g.upstream = upstreamURL
		root.set("upstream", str(upstreamURL))
	}
	price, err := g.p.optAmount(fmt.Sprintf("Monthly price of 1 GB of volume storage in USD, used by budgets (empty for %.2f)", config.DefaultVolumePrice))
	if err != nil {
		return nil, nil, err
	}
	if price != nil {
		root.set("volume_price_per_gb_usd", amount(*price))
	}
	timeout, err := g.p.text("How long a pending change is remembered (empty for 1h)", "", true, checkDuration, nil)
	if err != nil {
		return nil, nil, err
	}
	if timeout != "" {
		root.set("pending_timeout", str(timeout))
	}
	keys = &yaml.Node{Kind: yaml.SequenceNode}
	root.set("keys", keys)
	return &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{root.node}}, keys, nil
}

func checkURL(value string) error {
	u, err := url.Parse(value)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("%q is not a URL with a scheme and a host", value)
	}
	return nil
}

func checkDuration(value string) error {
	d, err := time.ParseDuration(value)
	if err != nil || d <= 0 {
		return fmt.Errorf("%q is not a positive duration such as 30m or 1h", value)
	}
	return nil
}

var envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// envSuffix turns a key name into the end of an environment variable name.
func envSuffix(name string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(name) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	return b.String()
}

// unused returns a check that refuses a value already in taken.
func unused(taken map[string]bool, what string) func(string) error {
	return func(value string) error {
		if taken[value] {
			return fmt.Errorf("%s %q is already used by another key", what, value)
		}
		return nil
	}
}

func envName(taken map[string]bool, what string) func(string) error {
	return func(value string) error {
		if !envNameRe.MatchString(value) {
			return fmt.Errorf("%q is not an environment variable name", value)
		}
		return unused(taken, what)(value)
	}
}

// section is one policy section of a key.
type section struct {
	name  string
	label string
	ask   func(g *generator) (*yaml.Node, error)
}

// sections are in the order of config.Key.
var sections = []section{
	{"droplets", "Droplets", (*generator).droplets},
	{"volumes", "volumes", (*generator).volumes},
	{"firewalls", "firewalls", (*generator).firewalls},
	{"vpcs", "VPCs", (*generator).vpcs},
	{"domains", "domains", (*generator).domains},
	{"reserved_ips", "reserved IPs", (*generator).reservedIPs},
	{"ssh_keys", "SSH keys", accessSection("SSH keys")},
	{"tags", "tags", accessSection("tags")},
	{"load_balancers", "load balancers", (*generator).loadBalancers},
	{"projects", "projects", (*generator).projects},
	{"snapshots", "snapshots", (*generator).snapshots},
	{"databases", "managed databases", (*generator).databases},
	{"kubernetes", "Kubernetes", (*generator).kubernetes},
}

// key asks for one key and returns it with its node.
func (g *generator) key(ctx context.Context) (Key, *yaml.Node, error) {
	var key Key
	var err error
	m := newMap(false)

	if key.Name, err = g.p.text("Key name, used in logs", "", false, unused(g.names, "name"), nil); err != nil {
		return key, nil, err
	}
	g.names[key.Name] = true
	m.set("name", str(key.Name))

	suffix := envSuffix(key.Name)
	if key.KeyEnv, err = g.p.text("Environment variable holding the value the agent sends as its token",
		"DIGITALOCEAN_PROXY_KEY_"+suffix, false, envName(g.keyEnvs, "key_env"), nil); err != nil {
		return key, nil, err
	}
	g.keyEnvs[key.KeyEnv] = true
	m.set("key_env", str(key.KeyEnv))

	if key.TokenEnv, err = g.p.text("Environment variable holding the real DigitalOcean token of this key's team",
		"DO_TOKEN_"+suffix, false, envName(g.tokenEnvs, "token_env"), nil); err != nil {
		return key, nil, err
	}
	g.tokenEnvs[key.TokenEnv] = true
	m.set("token_env", str(key.TokenEnv))

	g.lookups(ctx, key.TokenEnv)

	audit, err := g.p.yesNo("Audit mode: log what would be rejected and forward it anyway?", false)
	if err != nil {
		return key, nil, err
	}
	if audit {
		m.set("audit", boolean(true))
	}
	budget, err := g.p.optAmount("Monthly budget in USD for Droplets, Kubernetes nodes and volumes (empty for none)")
	if err != nil {
		return key, nil, err
	}
	if budget != nil {
		m.set("budget_monthly_usd", amount(*budget))
	}

	for _, s := range sections {
		allow, err := g.p.yesNo(fmt.Sprintf("Allow %s?", s.label), false)
		if err != nil {
			return key, nil, err
		}
		if !allow {
			continue
		}
		node, err := s.ask(g)
		if err != nil {
			return key, nil, err
		}
		m.set(s.name, node)
	}
	return key, m.node, nil
}

// lookups picks the catalog for a key. With the key's token in the
// environment, typed values are checked against DigitalOcean's lists.
func (g *generator) lookups(ctx context.Context, tokenEnv string) {
	token := g.opts.Getenv(tokenEnv)
	if token == "" {
		g.cat = emptyCatalog()
		g.p.ui.Output(fmt.Sprintf("Lookups are off: %s is not set, so regions, sizes and images are not checked against DigitalOcean.", tokenEnv))
		return
	}
	g.p.ui.Output(fmt.Sprintf("Lookups are on: regions, sizes and images are checked against DigitalOcean with the token in %s. Answer ? to list them.", tokenEnv))
	if cat, ok := g.catalogs[token]; ok {
		g.cat = cat
		return
	}
	base, err := url.Parse(g.upstream)
	if err != nil {
		g.cat = emptyCatalog()
		return
	}
	client := &upstream.Client{Base: base, HTTP: g.opts.HTTP}
	g.cat = loadCatalog(ctx, client, token, g.opts.Timeout, g.p.ui)
	g.catalogs[token] = g.cat
}

// slugs asks for a list of values of one kind.
func (g *generator) slugs(label string, optional bool, k *kind) ([]string, error) {
	return g.p.list(label, optional, g.p.check(k), g.p.help(k))
}

// override asks for a list that replaces the section's list for one entry.
// It can only be left empty when the section has a list.
func (g *generator) override(what, entry, sectionName string, sectionList []string, k *kind) ([]string, error) {
	if len(sectionList) > 0 {
		return g.slugs(fmt.Sprintf("  %s for %s, comma-separated (empty to use the section's)", what, entry), true, k)
	}
	return g.slugs(fmt.Sprintf("  %s for %s, comma-separated (required, %s has none)", what, entry, sectionName), false, k)
}

// entries asks for named entries until an empty name, at least one. each
// asks for the entry's fields.
func (g *generator) entries(what string, k *kind, each func(name string) (*yaml.Node, error)) (*yaml.Node, error) {
	m := newMap(false)
	seen := map[string]bool{}
	for {
		label := what
		if m.len() > 0 {
			label = "Another " + lowerFirst(what) + " (empty to finish)"
		}
		name, err := g.p.text(label, "", m.len() > 0, func(value string) error {
			if seen[value] {
				return fmt.Errorf("%q is already listed", value)
			}
			return g.p.check(k)(value)
		}, g.p.help(k))
		if err != nil {
			return nil, err
		}
		if name == "" {
			return m.node, nil
		}
		seen[name] = true
		node, err := each(name)
		if err != nil {
			return nil, err
		}
		m.set(name, node)
	}
}

// lowerFirst lowers the first letter, unless the word is a name.
func lowerFirst(s string) string {
	for _, name := range []string{"Droplet", "Kubernetes"} {
		if strings.HasPrefix(s, name) {
			return s
		}
	}
	return strings.ToLower(s[:1]) + s[1:]
}

func (g *generator) droplets() (*yaml.Node, error) {
	m := newMap(false)
	limit, err := g.p.optInteger("Most Droplets of any size (empty for no overall cap)", 0, true)
	if err != nil {
		return nil, err
	}
	m.setInt("max", limit)
	regions, err := g.slugs("Default regions for Droplet sizes, comma-separated (empty for none)", true, g.cat.regions)
	if err != nil {
		return nil, err
	}
	m.setStrs("regions", regions)
	images, err := g.slugs("Default images for Droplet sizes, comma-separated (empty for none)", true, g.cat.images)
	if err != nil {
		return nil, err
	}
	m.setStrs("images", images)
	backups, err := g.p.yesNo("Allow Droplet backups?", false)
	if err != nil {
		return nil, err
	}
	if backups {
		m.set("backups", boolean(true))
	}
	sizes, err := g.entries("Droplet size", g.cat.sizes, func(name string) (*yaml.Node, error) {
		size := newMap(true)
		limit, err := g.p.integer(fmt.Sprintf("  Most Droplets of size %s", name), 1)
		if err != nil {
			return nil, err
		}
		size.set("max", integer(limit))
		own, err := g.override("Regions", name, "droplets.regions", regions, g.cat.regions)
		if err != nil {
			return nil, err
		}
		size.setStrs("regions", own)
		if own, err = g.override("Images", name, "droplets.images", images, g.cat.images); err != nil {
			return nil, err
		}
		size.setStrs("images", own)
		return size.node, nil
	})
	if err != nil {
		return nil, err
	}
	m.set("sizes", sizes)
	return m.node, nil
}

func (g *generator) volumes() (*yaml.Node, error) {
	m := newMap(false)
	limit, err := g.p.optInteger("Most volumes of any size (empty for no overall cap)", 0, true)
	if err != nil {
		return nil, err
	}
	m.setInt("max", limit)
	regions, err := g.slugs("Default regions for volume classes, comma-separated (empty for none)", true, g.cat.regions)
	if err != nil {
		return nil, err
	}
	m.setStrs("regions", regions)

	classes := &yaml.Node{Kind: yaml.SequenceNode}
	seen := map[int]bool{}
	for {
		label := "Volume class: largest volume size in GB"
		if len(classes.Content) > 0 {
			label = "Another volume class: largest volume size in GB (empty to finish)"
		}
		var gb int
		answer, err := g.p.text(label, "", len(classes.Content) > 0, func(value string) error {
			n, err := parseInt(value, 1)
			if err != nil {
				return err
			}
			if seen[n] {
				return fmt.Errorf("%d GB is used by another class", n)
			}
			gb = n
			return nil
		}, nil)
		if err != nil {
			return nil, err
		}
		if answer == "" {
			break
		}
		seen[gb] = true
		class := newMap(true)
		class.set("max_size_gb", integer(gb))
		entry := fmt.Sprintf("volumes up to %d GB", gb)
		limit, err := g.p.integer("  Most "+entry, 1)
		if err != nil {
			return nil, err
		}
		class.set("max", integer(limit))
		own, err := g.override("Regions", entry, "volumes.regions", regions, g.cat.regions)
		if err != nil {
			return nil, err
		}
		class.setStrs("regions", own)
		classes.Content = append(classes.Content, class.node)
	}
	m.set("classes", classes)

	limits := newMap(false)
	limited := map[string]bool{}
	for {
		region, err := g.p.text("Region to cap the total volume size in (empty to finish)", "", true, func(value string) error {
			if limited[value] {
				return fmt.Errorf("%q already has a cap", value)
			}
			return g.p.check(g.cat.regions)(value)
		}, g.p.help(g.cat.regions))
		if err != nil {
			return nil, err
		}
		if region == "" {
			break
		}
		limited[region] = true
		total, err := g.p.integer(fmt.Sprintf("  Most GB of volumes in %s", region), 0)
		if err != nil {
			return nil, err
		}
		limit := newMap(true)
		limit.set("max_total_gb", integer(total))
		limits.set(region, limit.node)
	}
	if limits.len() > 0 {
		m.set("region_limits", limits.node)
	}
	return m.node, nil
}

// count asks for a required cap.
func (g *generator) count(m *mapping, field, label string, minimum int) error {
	n, err := g.p.integer(label, minimum)
	if err != nil {
		return err
	}
	m.set(field, integer(n))
	return nil
}

// regionList asks for a required region list.
func (g *generator) regionList(m *mapping, label string, k *kind) error {
	regions, err := g.slugs(label, false, k)
	if err != nil {
		return err
	}
	m.set("regions", strs(regions))
	return nil
}

func (g *generator) firewalls() (*yaml.Node, error) {
	m := newMap(true)
	return m.node, g.count(m, "max", "Most firewalls (0 allows reads and deletes only)", 0)
}

func (g *generator) vpcs() (*yaml.Node, error) {
	m := newMap(true)
	if err := g.count(m, "max", "Most VPCs, including the default VPC of each region (0 allows reads and deletes only)", 0); err != nil {
		return nil, err
	}
	return m.node, g.regionList(m, "Regions VPCs can be created in, comma-separated", g.cat.regions)
}

func (g *generator) domains() (*yaml.Node, error) {
	for {
		m := newMap(true)
		limit, err := g.p.optInteger("Most domains (empty for no cap, 0 allows reads and deletes only)", 0, true)
		if err != nil {
			return nil, err
		}
		m.setInt("max", limit)
		names, err := g.p.list("Domains the key may create and use, comma-separated (empty for any)", true, nil, nil)
		if err != nil {
			return nil, err
		}
		m.setStrs("names", names)
		if m.len() > 0 {
			return m.node, nil
		}
		g.p.retry("Domains need a cap, a list of names, or both.")
	}
}

func (g *generator) reservedIPs() (*yaml.Node, error) {
	m := newMap(true)
	if err := g.count(m, "max", "Most reserved IPs (0 allows reads and deletes only)", 0); err != nil {
		return nil, err
	}
	return m.node, g.regionList(m, "Regions reserved IPs can be created in, comma-separated", g.cat.regions)
}

// accessSection returns the question for a section that is read-only or
// writable.
func accessSection(label string) func(g *generator) (*yaml.Node, error) {
	return func(g *generator) (*yaml.Node, error) {
		m := newMap(true)
		access, err := g.p.choice("Access to "+label, []string{"read", "write"}, "read")
		if err != nil {
			return nil, err
		}
		m.set("access", str(access))
		return m.node, nil
	}
}

var loadBalancerTypes = []string{"REGIONAL", "REGIONAL_NETWORK", "GLOBAL"}

func (g *generator) loadBalancers() (*yaml.Node, error) {
	m := newMap(true)
	if err := g.count(m, "max", "Most load balancers (0 allows reads and deletes only)", 0); err != nil {
		return nil, err
	}
	if err := g.count(m, "max_size_unit", "Largest load balancer size, in size units", 1); err != nil {
		return nil, err
	}
	if err := g.regionList(m, "Regions load balancers can be created in, comma-separated", g.cat.regions); err != nil {
		return nil, err
	}
	types, err := g.p.list("Load balancer types, comma-separated ("+strings.Join(loadBalancerTypes, ", ")+")", false, func(value string) error {
		for _, t := range loadBalancerTypes {
			if value == t {
				return nil
			}
		}
		return fmt.Errorf("%q is not one of %s", value, strings.Join(loadBalancerTypes, ", "))
	}, nil)
	if err != nil {
		return nil, err
	}
	m.set("types", strs(types))
	return m.node, nil
}

func (g *generator) projects() (*yaml.Node, error) {
	m := newMap(true)
	return m.node, g.count(m, "max", "Most projects, including the team's default project (0 allows reads and deletes only)", 0)
}

func (g *generator) snapshots() (*yaml.Node, error) {
	m := newMap(true)
	if err := g.count(m, "max_droplet", "Most Droplet snapshots", 0); err != nil {
		return nil, err
	}
	return m.node, g.count(m, "max_volume", "Most volume snapshots", 0)
}

func (g *generator) databases() (*yaml.Node, error) {
	m := newMap(false)
	limit, err := g.p.optInteger("Most database clusters (empty for no overall cap)", 0, true)
	if err != nil {
		return nil, err
	}
	m.setInt("max", limit)
	engines, err := g.slugs("Default engines for database sizes, comma-separated (empty for none)", true, g.cat.dbEngines)
	if err != nil {
		return nil, err
	}
	m.setStrs("engines", engines)
	regions, err := g.slugs("Default regions for database sizes, comma-separated (empty for none)", true, g.cat.dbRegions)
	if err != nil {
		return nil, err
	}
	m.setStrs("regions", regions)
	storage, err := g.p.optInteger("Largest storage_size_mib a request can ask for (empty to refuse storage_size_mib)", 0, true)
	if err != nil {
		return nil, err
	}
	m.setInt("max_storage_mib", storage)
	sizes, err := g.entries("Database node size", g.cat.dbSizes, func(name string) (*yaml.Node, error) {
		size := newMap(true)
		limit, err := g.p.integer(fmt.Sprintf("  Most nodes of size %s across clusters", name), 1)
		if err != nil {
			return nil, err
		}
		size.set("max", integer(limit))
		own, err := g.override("Engines", name, "databases.engines", engines, g.cat.dbEngines)
		if err != nil {
			return nil, err
		}
		size.setStrs("engines", own)
		if own, err = g.override("Regions", name, "databases.regions", regions, g.cat.dbRegions); err != nil {
			return nil, err
		}
		size.setStrs("regions", own)
		return size.node, nil
	})
	if err != nil {
		return nil, err
	}
	m.set("sizes", sizes)
	return m.node, nil
}

func (g *generator) kubernetes() (*yaml.Node, error) {
	m := newMap(false)
	if err := g.count(m, "max", "Most Kubernetes clusters (0 allows reads and deletes only)", 0); err != nil {
		return nil, err
	}
	if err := g.regionList(m, "Regions clusters can be created in, comma-separated", g.cat.kubernetesRegions); err != nil {
		return nil, err
	}
	ha, err := g.p.yesNo("Allow a high-availability control plane?", false)
	if err != nil {
		return nil, err
	}
	if ha {
		m.set("ha", boolean(true))
	}
	sizes, err := g.entries("Kubernetes node size", g.cat.kubernetesSz, func(name string) (*yaml.Node, error) {
		size := newMap(true)
		return size.node, g.count(size, "max", fmt.Sprintf("  Most nodes of size %s across pools and clusters", name), 1)
	})
	if err != nil {
		return nil, err
	}
	m.set("node_sizes", sizes)
	return m.node, nil
}
