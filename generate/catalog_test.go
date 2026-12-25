package generate

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// digitalOcean is a fake of the lists the generator looks up. A path in
// fail answers 403, and a path in stall never answers.
type digitalOcean struct {
	fail  map[string]bool
	stall map[string]bool
	token string
}

func (d *digitalOcean) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.token = r.Header.Get("Authorization")
	if d.fail[r.URL.Path] {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if d.stall[r.URL.Path] {
		<-r.Context().Done()
		return
	}
	page := r.URL.Query().Get("page")
	body := ""
	switch r.URL.Path {
	case "/v2/regions":
		body = `{"regions": [{"slug": "nyc1"}, {"slug": "nyc2"}, {"slug": "nyc3"}, {"slug": "sfo3"}]}`
	case "/v2/sizes":
		body = `{"sizes": [{"slug": "s-1vcpu-1gb", "price_monthly": 6}, {"slug": "s-1vcpu-2gb", "price_monthly": 12},
			{"slug": "s-1vcpu-3gb", "price_monthly": 14}, {"slug": "s-1vcpu-4gb", "price_monthly": 16},
			{"slug": "s-1vcpu-5gb", "price_monthly": 18}, {"slug": "s-1vcpu-6gb", "price_monthly": 20},
			{"slug": "s-1vcpu-7gb", "price_monthly": 22}]}`
	case "/v2/images":
		switch page {
		case "1":
			body = `{"images": [{"id": 1, "slug": "ubuntu-24-04-x64"}, {"id": 2, "slug": null}]}`
		case "2":
			body = `{"images": [{"id": 3, "slug": "debian-13-x64"}]}`
		default:
			body = `{"images": []}`
		}
	case "/v2/databases/options":
		body = `{"options": {
			"pg": {"regions": ["nyc3"], "layouts": [{"num_nodes": 1, "sizes": ["db-s-1vcpu-1gb"]}]},
			"mysql": {"regions": ["sfo3"], "layouts": [{"num_nodes": 1, "sizes": ["db-s-1vcpu-1gb", "db-s-2vcpu-4gb"]}]}}}`
	case "/v2/kubernetes/options":
		body = `{"options": {"regions": [{"name": "New York 3", "slug": "nyc3"}], "sizes": [{"name": "s-2vcpu-4gb", "slug": "s-2vcpu-4gb"}]}}`
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if page != "" && page != "1" && r.URL.Path != "/v2/images" {
		body = "{}"
	}
	fmt.Fprint(w, body)
}

// lookup runs the generator against a fake DigitalOcean, with the token of
// the first key set.
func lookup(t *testing.T, d *digitalOcean, sections map[string][]string) (*Result, *fake) {
	t.Helper()
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	opts := Options{
		HTTP:    srv.Client(),
		Timeout: 200 * time.Millisecond,
		Getenv: func(name string) string {
			if name == "DO_TOKEN_A" {
				return "real-token"
			}
			return ""
		},
	}
	return mustRun(t, opts, script([]string{srv.URL, "", ""}, key("a", sections), done))
}

func droplets(sizes ...string) map[string][]string {
	return map[string][]string{"droplets": append([]string{"", "nyc3", "ubuntu-24-04-x64", ""}, sizes...)}
}

func TestLookupsCheckValues(t *testing.T) {
	d := &digitalOcean{}
	result, ui := lookup(t, d, map[string][]string{
		// nyc9 is not a region and s-1vcpu-9gb not a size.
		"droplets": {"", "nyc9", "nyc3", "ubuntu-24-04-x64", "", "s-1vcpu-9gb", "s-1vcpu-1gb", "1", "", "", ""},
	})
	if d.token != "Bearer real-token" {
		t.Errorf("token sent: %q", d.token)
	}
	if !ui.printed("Lookups are on: regions, sizes and images are checked against DigitalOcean with the token in DO_TOKEN_A.") {
		t.Errorf("no lookups line:\n%s", strings.Join(ui.out, "\n"))
	}
	if !ui.printed(`Unknown region "nyc9", closest: nyc1, nyc2, nyc3.`) {
		t.Errorf("no region suggestion:\n%s", strings.Join(ui.out, "\n"))
	}
	// Seven sizes are one character away, and five are shown.
	if !ui.printed(`Unknown Droplet size "s-1vcpu-9gb", closest: s-1vcpu-1gb, s-1vcpu-2gb, s-1vcpu-3gb, s-1vcpu-4gb, s-1vcpu-5gb.`) {
		t.Errorf("no size suggestion capped at five:\n%s", strings.Join(ui.out, "\n"))
	}
	if !strings.Contains(string(result.YAML), "regions: [nyc3]") || !strings.Contains(string(result.YAML), "s-1vcpu-1gb: {max: 1}") {
		t.Errorf("YAML:\n%s", result.YAML)
	}
	if len(ui.warned) != 0 {
		t.Errorf("warnings %q", ui.warned)
	}
}

func TestLookupsListOnQuestionMark(t *testing.T) {
	_, ui := lookup(t, &digitalOcean{}, map[string][]string{
		"droplets": {"", "?", "nyc3", "ubuntu-24-04-x64", "", "?", "s-1vcpu-1gb", "1", "", "", ""},
	})
	for _, want := range []string{
		"  The regions DigitalOcean has:\n    nyc1\n    nyc2\n    nyc3\n    sfo3",
		"  The Droplet sizes DigitalOcean has:\n    s-1vcpu-1gb  $6.00 a month\n    s-1vcpu-2gb  $12.00 a month",
	} {
		if !ui.printed(want) {
			t.Errorf("not printed: %q in\n%s", want, strings.Join(ui.out, "\n"))
		}
	}
}

func TestLookupsOfImages(t *testing.T) {
	t.Run("a slug on the second page is known", func(t *testing.T) {
		result, ui := lookup(t, &digitalOcean{}, map[string][]string{
			"droplets": {"", "nyc3", "debian-13-x64", "", "s-1vcpu-1gb", "1", "", "", ""},
		})
		if !strings.Contains(string(result.YAML), "images: [debian-13-x64]") || ui.printed("does not list") {
			t.Errorf("YAML:\n%s\nprinted: %q", result.YAML, ui.out)
		}
	})
	t.Run("a numeric ID is not checked", func(t *testing.T) {
		result, _ := lookup(t, &digitalOcean{}, map[string][]string{
			"droplets": {"", "nyc3", "987654", "", "s-1vcpu-1gb", "1", "", "", ""},
		})
		if !strings.Contains(string(result.YAML), `images: ["987654"]`) {
			t.Errorf("YAML:\n%s", result.YAML)
		}
	})
	t.Run("an unknown slug is kept when confirmed", func(t *testing.T) {
		result, ui := lookup(t, &digitalOcean{}, map[string][]string{
			"droplets": {"", "nyc3", "ubuntu-24-04-x65", "y", "", "s-1vcpu-1gb", "1", "", "", ""},
		})
		if !strings.Contains(string(result.YAML), "images: [ubuntu-24-04-x65]") {
			t.Errorf("YAML:\n%s", result.YAML)
		}
		asked := strings.Join(ui.asked, "\n")
		if !strings.Contains(asked, `DigitalOcean does not list image "ubuntu-24-04-x65", closest: ubuntu-24-04-x64. Keep it? [y/N]:`) {
			t.Errorf("asked:\n%s", asked)
		}
	})
	t.Run("an unknown slug is asked for again when declined", func(t *testing.T) {
		result, ui := lookup(t, &digitalOcean{}, map[string][]string{
			"droplets": {"", "nyc3", "ubuntu-24-04-x65", "n", "ubuntu-24-04-x64", "", "s-1vcpu-1gb", "1", "", "", ""},
		})
		if !strings.Contains(string(result.YAML), "images: [ubuntu-24-04-x64]") || !ui.printed(`Image "ubuntu-24-04-x65" was not kept.`) {
			t.Errorf("YAML:\n%s\nprinted: %q", result.YAML, ui.out)
		}
	})
}

func TestLookupsOfDatabaseAndKubernetesOptions(t *testing.T) {
	result, ui := lookup(t, &digitalOcean{}, map[string][]string{
		// postgres is not an engine name, sfo3 is a database region of
		// mysql, and s-9vcpu is not a node size.
		"databases":  {"", "postgres", "pg", "nyc3 sfo3", "", "db-s-9vcpu", "db-s-2vcpu-4gb", "1", "", "", ""},
		"kubernetes": {"1", "sfo3", "nyc3", "", "s-9vcpu-4gb", "s-2vcpu-4gb", "1", ""},
	})
	for _, want := range []string{
		`Unknown database engine "postgres".`,
		`Unknown database size "db-s-9vcpu"`,
		`Unknown Kubernetes region "sfo3".`,
		`Unknown Kubernetes node size "s-9vcpu-4gb", closest: s-2vcpu-4gb.`,
	} {
		if !ui.printed(want) {
			t.Errorf("not printed: %q in\n%s", want, strings.Join(ui.out, "\n"))
		}
	}
	if !strings.Contains(string(result.YAML), "engines: [pg]") || !strings.Contains(string(result.YAML), "s-2vcpu-4gb: {max: 1}") {
		t.Errorf("YAML:\n%s", result.YAML)
	}
}

func TestLookupThatIsRefusedFallsBack(t *testing.T) {
	d := &digitalOcean{fail: map[string]bool{"/v2/sizes": true}}
	// not-a-size is accepted, because sizes could not be fetched. Regions
	// are still checked.
	result, ui := lookup(t, d, map[string][]string{
		"droplets": {"", "nyc9", "nyc3", "ubuntu-24-04-x64", "", "not-a-size", "1", "", "", ""},
	})
	if len(ui.warned) != 1 || !strings.Contains(ui.warned[0], "Could not fetch the Droplet sizes from DigitalOcean, so they are not checked: GET /v2/sizes returned 403") {
		t.Fatalf("warnings %q", ui.warned)
	}
	if !ui.printed(`Unknown region "nyc9"`) || !strings.Contains(string(result.YAML), "not-a-size: {max: 1}") {
		t.Errorf("YAML:\n%s\nprinted: %q", result.YAML, ui.out)
	}
}

func TestLookupThatStallsFallsBack(t *testing.T) {
	d := &digitalOcean{stall: map[string]bool{"/v2/regions": true}}
	result, ui := lookup(t, d, droplets("s-1vcpu-1gb", "1", "nyc9", "", ""))
	if len(ui.warned) != 1 || !strings.Contains(ui.warned[0], "Could not fetch the regions from DigitalOcean") {
		t.Fatalf("warnings %q", ui.warned)
	}
	if !strings.Contains(string(result.YAML), "s-1vcpu-1gb: {max: 1, regions: [nyc9]}") {
		t.Errorf("YAML:\n%s", result.YAML)
	}
}

func TestLookupsAreFetchedOncePerToken(t *testing.T) {
	requests := 0
	d := &digitalOcean{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/regions" && r.URL.Query().Get("page") == "1" {
			requests++
		}
		d.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	opts := Options{HTTP: srv.Client(), Getenv: func(string) string { return "shared-token" }}
	firewalls := map[string][]string{"firewalls": {"1"}}
	mustRun(t, opts, script([]string{srv.URL, "", ""}, key("a", firewalls), another, key("b", firewalls), done))
	if requests != 1 {
		t.Errorf("regions were fetched %d times", requests)
	}
}
