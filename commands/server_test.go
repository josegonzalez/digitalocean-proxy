package commands

import (
	"errors"
	"strings"
	"testing"
)

const valid = "keys:\n  - {name: a, key_env: K, token_env: T, firewalls: {max: 1}}\n"

func env(config string) func(string) string {
	return func(name string) string {
		switch name {
		case ConfigEnv:
			return config
		case "K":
			return "key"
		case "T":
			return "token"
		}
		return ""
	}
}

func noFile(path string) ([]byte, error) { return nil, errors.New("read of " + path) }

func TestLoadConfig(t *testing.T) {
	t.Run("from the variable, no file read", func(t *testing.T) {
		cfg, err := LoadConfig(env(valid), noFile, DefaultConfigPath, false)
		if err != nil || cfg.Keys[0].Name != "a" {
			t.Fatalf("cfg %v err %v", cfg, err)
		}
	})
	t.Run("variable and explicit flag", func(t *testing.T) {
		_, err := LoadConfig(env(valid), noFile, "x.yml", true)
		if err == nil || !strings.Contains(err.Error(), ConfigEnv) || !strings.Contains(err.Error(), "--config") {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("variable empty reads the file", func(t *testing.T) {
		read := ""
		cfg, err := LoadConfig(env(""), func(path string) ([]byte, error) {
			read = path
			return []byte(valid), nil
		}, "x.yml", true)
		if err != nil || read != "x.yml" || cfg.Keys[0].Name != "a" {
			t.Fatalf("read %q err %v", read, err)
		}
	})
	t.Run("missing file", func(t *testing.T) {
		if _, err := LoadConfig(env(""), noFile, DefaultConfigPath, false); err == nil {
			t.Fatal("want an error")
		}
	})
	t.Run("invalid YAML in the variable", func(t *testing.T) {
		if _, err := LoadConfig(env("keys: ["), noFile, DefaultConfigPath, false); err == nil {
			t.Fatal("want an error")
		}
	})
}
