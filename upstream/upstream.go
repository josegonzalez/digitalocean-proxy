// Package upstream is the small DigitalOcean client the proxy uses for its
// own lookups: counts, listings and prices.
package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

// PerPage is the page size asked for when listing.
const PerPage = 200

// MaxPages is how many pages a listing may have before it is a failure.
const MaxPages = 100

// maxBody caps a lookup response.
const maxBody = 32 << 20

// Client reads from the DigitalOcean API.
type Client struct {
	Base *url.URL
	HTTP *http.Client
}

func (c *Client) get(ctx context.Context, token, path string, query url.Values) (map[string]json.RawMessage, error) {
	u := *c.Base
	u.Path = path
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		return nil, fmt.Errorf("GET %s returned %d", path, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("GET %s: %w", path, err)
	}
	return out, nil
}

// Get returns the top-level fields of the JSON object at path. It is for
// endpoints that are not a pageable collection.
func (c *Client) Get(ctx context.Context, token, path string, query url.Values) (map[string]json.RawMessage, error) {
	return c.get(ctx, token, path, query)
}

// Total returns meta.total for a collection. pathQuery may carry a query.
func (c *Client) Total(ctx context.Context, token, pathQuery string) (int, error) {
	u, err := url.Parse(pathQuery)
	if err != nil {
		return 0, err
	}
	query := u.Query()
	query.Set("per_page", "1")
	body, err := c.get(ctx, token, u.Path, query)
	if err != nil {
		return 0, err
	}
	var meta struct {
		Total *int `json:"total"`
	}
	if err := json.Unmarshal(body["meta"], &meta); err != nil || meta.Total == nil {
		return 0, fmt.Errorf("GET %s has no meta.total", u.Path)
	}
	return *meta.Total, nil
}

// List returns every item of a collection. Pages are fetched until one comes
// back empty or adds no item not already seen. Items are told apart by
// idField.
func (c *Client) List(ctx context.Context, token, path, collection, idField string) ([]json.RawMessage, error) {
	seen := map[string]bool{}
	var items []json.RawMessage
	for page := 1; page <= MaxPages; page++ {
		query := url.Values{"per_page": {strconv.Itoa(PerPage)}, "page": {strconv.Itoa(page)}}
		body, err := c.get(ctx, token, path, query)
		if err != nil {
			return nil, err
		}
		var pageItems []json.RawMessage
		if raw := body[collection]; raw != nil {
			if err := json.Unmarshal(raw, &pageItems); err != nil {
				return nil, fmt.Errorf("GET %s: %w", path, err)
			}
		}
		added := 0
		for _, item := range pageItems {
			id, err := ItemID(item, idField)
			if err != nil {
				return nil, fmt.Errorf("GET %s: %w", path, err)
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			items = append(items, item)
			added++
		}
		if added == 0 {
			return items, nil
		}
	}
	return nil, fmt.Errorf("GET %s is still returning items after %d pages", path, MaxPages)
}

// ItemID returns an item's identifying field as text.
func ItemID(item json.RawMessage, idField string) (string, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(item, &obj); err != nil {
		return "", err
	}
	return Text(obj[idField], idField)
}

// Text reads a JSON string or number as text.
func Text(raw json.RawMessage, field string) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return "", fmt.Errorf("item has no %s", field)
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil || s == "" {
			return "", fmt.Errorf("item has no %s", field)
		}
		return s, nil
	}
	var n json.Number
	if err := json.Unmarshal(trimmed, &n); err != nil {
		return "", errors.New("item " + field + " is not a string or number")
	}
	return n.String(), nil
}
