package generate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/josegonzalez/cli-skeleton/command"

	"github.com/josegonzalez/digitalocean-proxy/upstream"
)

// maxSuggestions is how many close matches an unknown value is shown.
const maxSuggestions = 5

// kind is one sort of value a config names, such as a region. Without
// items, values of the kind are not checked.
type kind struct {
	// name and plural are how the kind is called in messages.
	name   string
	plural string

	// items are the values DigitalOcean has, sorted. Nil when they were
	// not fetched.
	items []string

	// detail is extra text shown next to an item in the list.
	detail map[string]string

	// loose kinds accept a value that is not in items once the user has
	// confirmed it.
	loose bool
}

func (k *kind) has(value string) bool {
	i := sort.SearchStrings(k.items, value)
	return i < len(k.items) && k.items[i] == value
}

// closest returns up to maxSuggestions items that look like value.
func (k *kind) closest(value string) []string {
	matches := command.Suggest(value, k.items)
	if len(matches) > maxSuggestions {
		matches = matches[:maxSuggestions]
	}
	return matches
}

// Catalog holds what DigitalOcean offers, for checking typed values.
type Catalog struct {
	regions, sizes, images          *kind
	dbEngines, dbRegions, dbSizes   *kind
	kubernetesRegions, kubernetesSz *kind
}

// emptyCatalog returns a catalog that checks nothing.
func emptyCatalog() *Catalog {
	return &Catalog{
		regions:           &kind{name: "region", plural: "regions"},
		sizes:             &kind{name: "Droplet size", plural: "Droplet sizes"},
		images:            &kind{name: "image", plural: "images", loose: true},
		dbEngines:         &kind{name: "database engine", plural: "database engines"},
		dbRegions:         &kind{name: "database region", plural: "database regions"},
		dbSizes:           &kind{name: "database size", plural: "database sizes"},
		kubernetesRegions: &kind{name: "Kubernetes region", plural: "Kubernetes regions"},
		kubernetesSz:      &kind{name: "Kubernetes node size", plural: "Kubernetes node sizes"},
	}
}

// loadCatalog fetches the lists with token. Each list is fetched on its
// own: one that fails is warned about once and its values go unchecked.
func loadCatalog(ctx context.Context, client *upstream.Client, token string, timeout time.Duration, ui Asker) *Catalog {
	c := emptyCatalog()
	fetch := func(kinds []*kind, fn func(context.Context) error) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		if err := fn(ctx); err != nil {
			names := make([]string, 0, len(kinds))
			for _, k := range kinds {
				k.items, k.detail = nil, nil
				names = append(names, k.plural)
			}
			ui.Warn(fmt.Sprintf("Could not fetch the %s from DigitalOcean, so they are not checked: %v", strings.Join(names, " and "), err))
			return
		}
		for _, k := range kinds {
			if k.items == nil {
				k.items = []string{}
			}
			sort.Strings(k.items)
		}
	}

	fetch([]*kind{c.regions}, func(ctx context.Context) error {
		items, err := client.List(ctx, token, "/v2/regions", "regions", "slug")
		if err != nil {
			return err
		}
		for _, item := range items {
			slug, _ := upstream.ItemID(item, "slug")
			c.regions.items = append(c.regions.items, slug)
		}
		return nil
	})
	fetch([]*kind{c.sizes}, func(ctx context.Context) error {
		items, err := client.List(ctx, token, "/v2/sizes", "sizes", "slug")
		if err != nil {
			return err
		}
		c.sizes.detail = map[string]string{}
		for _, item := range items {
			var size struct {
				Slug         string   `json:"slug"`
				PriceMonthly *float64 `json:"price_monthly"`
			}
			if err := json.Unmarshal(item, &size); err != nil {
				return err
			}
			c.sizes.items = append(c.sizes.items, size.Slug)
			if size.PriceMonthly != nil {
				c.sizes.detail[size.Slug] = fmt.Sprintf("$%.2f a month", *size.PriceMonthly)
			}
		}
		return nil
	})
	fetch([]*kind{c.images}, func(ctx context.Context) error {
		items, err := client.List(ctx, token, "/v2/images", "images", "id")
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, item := range items {
			var image struct {
				Slug string `json:"slug"`
			}
			if err := json.Unmarshal(item, &image); err != nil {
				return err
			}
			if image.Slug != "" && !seen[image.Slug] {
				seen[image.Slug] = true
				c.images.items = append(c.images.items, image.Slug)
			}
		}
		return nil
	})
	fetch([]*kind{c.dbEngines, c.dbRegions, c.dbSizes}, func(ctx context.Context) error {
		body, err := client.Get(ctx, token, "/v2/databases/options", nil)
		if err != nil {
			return err
		}
		var engines map[string]struct {
			Regions []string `json:"regions"`
			Layouts []struct {
				Sizes []string `json:"sizes"`
			} `json:"layouts"`
		}
		if err := decodeOptions(body, &engines); err != nil {
			return err
		}
		regions, sizes := map[string]bool{}, map[string]bool{}
		for engine, options := range engines {
			c.dbEngines.items = append(c.dbEngines.items, engine)
			for _, region := range options.Regions {
				regions[region] = true
			}
			for _, layout := range options.Layouts {
				for _, size := range layout.Sizes {
					sizes[size] = true
				}
			}
		}
		c.dbRegions.items = keys(regions)
		c.dbSizes.items = keys(sizes)
		return nil
	})
	fetch([]*kind{c.kubernetesRegions, c.kubernetesSz}, func(ctx context.Context) error {
		body, err := client.Get(ctx, token, "/v2/kubernetes/options", nil)
		if err != nil {
			return err
		}
		var options struct {
			Regions []struct {
				Slug string `json:"slug"`
			} `json:"regions"`
			Sizes []struct {
				Slug string `json:"slug"`
			} `json:"sizes"`
		}
		if err := decodeOptions(body, &options); err != nil {
			return err
		}
		for _, region := range options.Regions {
			c.kubernetesRegions.items = append(c.kubernetesRegions.items, region.Slug)
		}
		for _, size := range options.Sizes {
			c.kubernetesSz.items = append(c.kubernetesSz.items, size.Slug)
		}
		return nil
	})
	return c
}

// decodeOptions decodes the options field of an options response.
func decodeOptions(body map[string]json.RawMessage, into any) error {
	raw, ok := body["options"]
	if !ok {
		return errors.New("the response has no options")
	}
	return json.Unmarshal(raw, into)
}

func keys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for key := range set {
		out = append(out, key)
	}
	return out
}

// check returns the check for one value of k. A kind without items checks
// nothing.
func (p *prompter) check(k *kind) func(string) error {
	return func(value string) error {
		if k.items == nil || k.has(value) {
			return nil
		}
		hint := ""
		if closest := k.closest(value); len(closest) > 0 {
			hint = ", closest: " + strings.Join(closest, ", ")
		}
		if !k.loose {
			return fmt.Errorf("unknown %s %q%s", k.name, value, hint)
		}
		// An image can also be the numeric ID of a snapshot or a
		// private image, or a slug DigitalOcean does not list.
		if isDigits(value) {
			return nil
		}
		keep, err := p.yesNo(fmt.Sprintf("  DigitalOcean does not list %s %q%s. Keep it?", k.name, value, hint), false)
		if err != nil {
			return err
		}
		if !keep {
			return fmt.Errorf("%s %q was not kept", k.name, value)
		}
		return nil
	}
}

// help returns what an answer of "?" prints for k, or nil when k has no
// items to show.
func (p *prompter) help(k *kind) func() {
	if k.items == nil {
		return nil
	}
	return func() {
		p.ui.Output(fmt.Sprintf("  The %s DigitalOcean has:", k.plural))
		for _, item := range k.items {
			line := "    " + item
			if detail := k.detail[item]; detail != "" {
				line += "  " + detail
			}
			p.ui.Output(line)
		}
	}
}

func isDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
