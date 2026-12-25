package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	invopop "github.com/invopop/jsonschema"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// SchemaURL is where the committed copy of the JSON schema is published. It
// is also the schema's $id.
const SchemaURL = "https://raw.githubusercontent.com/josegonzalez/digitalocean-proxy/main/schema.json"

// Schema returns the JSON schema of the config, generated from the Config
// struct and its tags.
func Schema() ([]byte, error) {
	r := &invopop.Reflector{
		FieldNameTag:               "yaml",
		RequiredFromJSONSchemaTags: true,
		ExpandedStruct:             true,
		Anonymous:                  true,
	}
	s := r.Reflect(&Config{})
	s.ID = SchemaURL
	s.Title = "digitalocean-proxy config"

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(s); err != nil {
		return nil, fmt.Errorf("encoding the schema: %w", err)
	}
	return buf.Bytes(), nil
}

// minProperties requires at least one entry in the map property name of s.
func minProperties(s *invopop.Schema, name string) {
	if p, ok := s.Properties.Get(name); ok {
		p.MinProperties = atLeastOne()
	}
}

// imageItems lets an image list hold image IDs as numbers next to slugs.
func imageItems(s *invopop.Schema) {
	if p, ok := s.Properties.Get("images"); ok {
		p.Items = &invopop.Schema{AnyOf: []*invopop.Schema{{Type: "string"}, {Type: "integer"}}}
	}
}

func atLeastOne() *uint64 {
	v := uint64(1)
	return &v
}

// JSONSchemaExtend adds what struct tags can't express.
func (Droplets) JSONSchemaExtend(s *invopop.Schema) {
	minProperties(s, "sizes")
	imageItems(s)
}

// JSONSchemaExtend adds what struct tags can't express.
func (DropletSize) JSONSchemaExtend(s *invopop.Schema) {
	imageItems(s)
}

// JSONSchemaExtend adds what struct tags can't express.
func (Volumes) JSONSchemaExtend(s *invopop.Schema) {
	minProperties(s, "region_limits")
}

// JSONSchemaExtend requires at least one of max and names.
func (Domains) JSONSchemaExtend(s *invopop.Schema) {
	s.MinProperties = atLeastOne()
}

// JSONSchemaExtend adds what struct tags can't express.
func (Databases) JSONSchemaExtend(s *invopop.Schema) {
	minProperties(s, "sizes")
}

// JSONSchemaExtend adds what struct tags can't express.
func (Kubernetes) JSONSchemaExtend(s *invopop.Schema) {
	minProperties(s, "node_sizes")
}

var compiled = sync.OnceValues(func() (*jsonschema.Schema, error) {
	data, err := Schema()
	if err != nil {
		return nil, err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("reading the schema: %w", err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource(SchemaURL, doc); err != nil {
		return nil, fmt.Errorf("loading the schema: %w", err)
	}
	s, err := c.Compile(SchemaURL)
	if err != nil {
		return nil, fmt.Errorf("compiling the schema: %w", err)
	}
	return s, nil
})

// checkSchema validates a decoded YAML document against the schema and adds
// every violation to p.
func checkSchema(doc any, p *problems) error {
	schema, err := compiled()
	if err != nil {
		return err
	}
	doc = normalize(doc)
	err = schema.Validate(doc)
	if err == nil {
		return nil
	}
	var invalid *jsonschema.ValidationError
	if !errors.As(err, &invalid) {
		return fmt.Errorf("checking the config against the schema: %w", err)
	}
	collect(doc, invalid, message.NewPrinter(language.English), p)
	return nil
}

// collect turns the leaves of a validation error tree into problems.
func collect(doc any, e *jsonschema.ValidationError, printer *message.Printer, p *problems) {
	switch k := e.ErrorKind.(type) {
	case *kind.Required:
		for _, name := range k.Missing {
			p.add(location(doc, child(e.InstanceLocation, name)), "is required")
		}
		return
	case *kind.AdditionalProperties:
		for _, name := range k.Properties {
			p.add(location(doc, child(e.InstanceLocation, name)), "unknown field")
		}
		return
	case *kind.AnyOf:
		p.add(location(doc, e.InstanceLocation), "must be a string or an integer")
		return
	case *kind.Minimum:
		p.add(location(doc, e.InstanceLocation), "must be at least "+k.Want.RatString())
		return
	case *kind.ExclusiveMinimum:
		p.add(location(doc, e.InstanceLocation), "must be greater than "+k.Want.RatString())
		return
	case *kind.MinItems, *kind.MinProperties, *kind.MinLength:
		p.add(location(doc, e.InstanceLocation), "must not be empty")
		return
	}
	if len(e.Causes) == 0 {
		p.add(location(doc, e.InstanceLocation), e.ErrorKind.LocalizedString(printer))
		return
	}
	for _, cause := range e.Causes {
		collect(doc, cause, printer, p)
	}
}

// child returns location with name added, without changing location.
func child(location []string, name string) []string {
	return append(append([]string{}, location...), name)
}

// location renders an instance location as a path such as
// keys[0].droplets.sizes.s-1vcpu-1gb.max. It follows doc to tell list
// indexes from map keys.
func location(doc any, segments []string) string {
	var b bytes.Buffer
	for _, segment := range segments {
		if list, ok := doc.([]any); ok {
			b.WriteString("[" + segment + "]")
			doc = nil
			if i, err := strconv.Atoi(segment); err == nil && i >= 0 && i < len(list) {
				doc = list[i]
			}
			continue
		}
		if b.Len() > 0 {
			b.WriteString(".")
		}
		b.WriteString(segment)
		if m, ok := doc.(map[string]any); ok {
			doc = m[segment]
		} else {
			doc = nil
		}
	}
	return b.String()
}

// normalize turns a document decoded by yaml into the types the schema
// validator knows.
func normalize(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for key, value := range v {
			v[key] = normalize(value)
		}
		return v
	case map[any]any:
		out := make(map[string]any, len(v))
		for key, value := range v {
			out[fmt.Sprint(key)] = normalize(value)
		}
		return out
	case []any:
		for i, value := range v {
			v[i] = normalize(value)
		}
		return v
	case time.Time:
		return v.Format(time.RFC3339)
	}
	return v
}
