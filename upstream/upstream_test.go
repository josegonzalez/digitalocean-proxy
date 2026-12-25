package upstream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func client(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	base, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &Client{Base: base, HTTP: srv.Client()}
}

func TestGet(t *testing.T) {
	t.Run("sends the path, query and token", func(t *testing.T) {
		var path, query, auth string
		c := client(t, func(w http.ResponseWriter, r *http.Request) {
			path, query, auth = r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization")
			_, _ = w.Write([]byte(`{"options":{"regions":["nyc3"]}}`))
		})
		body, err := c.Get(context.Background(), "tok", "/v2/kubernetes/options", url.Values{"a": {"b"}})
		if err != nil {
			t.Fatal(err)
		}
		if path != "/v2/kubernetes/options" || query != "a=b" || auth != "Bearer tok" {
			t.Errorf("path %q query %q auth %q", path, query, auth)
		}
		if got := string(body["options"]); got != `{"regions":["nyc3"]}` {
			t.Errorf("options %s", got)
		}
	})
	t.Run("a status other than 200 is an error", func(t *testing.T) {
		c := client(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		})
		_, err := c.Get(context.Background(), "tok", "/v2/databases/options", nil)
		if err == nil || !strings.Contains(err.Error(), "returned 403") {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("a body that is not a JSON object is an error", func(t *testing.T) {
		c := client(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`[`))
		})
		if _, err := c.Get(context.Background(), "tok", "/v2/databases/options", nil); err == nil {
			t.Fatal("want an error")
		}
	})
}
