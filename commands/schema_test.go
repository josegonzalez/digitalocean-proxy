package commands

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/josegonzalez/digitalocean-proxy/config"
)

func TestSchemaCommand(t *testing.T) {
	want, err := config.Schema()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("stdout", func(t *testing.T) {
		meta, ui := testMeta()
		var out bytes.Buffer
		c := &SchemaCommand{Meta: meta, Stdout: &out}
		if code := c.Run(nil); code != 0 {
			t.Fatalf("code %d err %q", code, ui.ErrorWriter.String())
		}
		if !bytes.Equal(out.Bytes(), want) {
			t.Errorf("stdout is not the schema:\n%s", out.String())
		}
	})
	t.Run("output file", func(t *testing.T) {
		meta, ui := testMeta()
		var out bytes.Buffer
		path := filepath.Join(t.TempDir(), "schema.json")
		c := &SchemaCommand{Meta: meta, Stdout: &out}
		if code := c.Run([]string{"--output", path}); code != 0 {
			t.Fatalf("code %d err %q", code, ui.ErrorWriter.String())
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) || out.Len() != 0 {
			t.Errorf("file differs from the schema, or stdout was written: %q", out.String())
		}
	})
	t.Run("unwritable output", func(t *testing.T) {
		meta, _ := testMeta()
		c := &SchemaCommand{Meta: meta}
		if code := c.Run([]string{"--output", filepath.Join(t.TempDir(), "missing", "schema.json")}); code == 0 {
			t.Error("exited 0")
		}
	})
}
