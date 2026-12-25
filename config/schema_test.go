package config

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestSchemaCompiles(t *testing.T) {
	if _, err := compiled(); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaShape(t *testing.T) {
	data, err := Schema()
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Schema     string                     `json:"$schema"`
		ID         string                     `json:"$id"`
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
		Defs       map[string]json.RawMessage `json:"$defs"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	if schema.Schema != "https://json-schema.org/draft/2020-12/schema" || schema.ID != SchemaURL {
		t.Errorf("$schema %q $id %q", schema.Schema, schema.ID)
	}
	if len(schema.Required) != 1 || schema.Required[0] != "keys" {
		t.Errorf("required %v", schema.Required)
	}
	for _, name := range []string{"upstream", "volume_price_per_gb_usd", "pending_timeout", "keys"} {
		if _, ok := schema.Properties[name]; !ok {
			t.Errorf("no property %q", name)
		}
	}
	if len(schema.Properties) != 4 {
		t.Errorf("%d top-level properties, want 4: resolved fields must stay out of the schema", len(schema.Properties))
	}
	if _, ok := schema.Defs["Key"]; !ok {
		t.Error("no Key definition")
	}
	if strings.Contains(string(data), "KeyValue") || strings.Contains(string(data), "UpstreamURL") {
		t.Error("the schema names a resolved field")
	}
}

// TestSchemaDescribesEveryField keeps editor hover text complete.
func TestSchemaDescribesEveryField(t *testing.T) {
	data, err := Schema()
	if err != nil {
		t.Fatal(err)
	}
	type object struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	var schema struct {
		object
		Defs map[string]object `json:"$defs"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	schema.Defs["(root)"] = schema.object
	for name, def := range schema.Defs {
		for property, p := range def.Properties {
			if p.Description == "" {
				t.Errorf("%s.%s has no description", name, property)
			}
		}
	}
}

func TestCommittedSchemaIsCurrent(t *testing.T) {
	want, err := Schema()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../schema.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("schema.json is out of date, run `make schema`")
	}
}

func TestExampleConfigNamesTheSchema(t *testing.T) {
	data, err := os.ReadFile("../digitalocean-proxy.example.yml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "# yaml-language-server: $schema="+SchemaURL+"\n") {
		t.Error("the example config does not point editors at the schema")
	}
	if _, err := Parse(data); err != nil {
		t.Error(err)
	}
}
