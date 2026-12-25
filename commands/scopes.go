package commands

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/josegonzalez/cli-skeleton/command"
	"github.com/posener/complete"
	flag "github.com/spf13/pflag"

	"github.com/josegonzalez/digitalocean-proxy/config"
	"github.com/josegonzalez/digitalocean-proxy/policy"
)

// ScopesCommand prints the DigitalOcean token scopes each key's policy needs.
type ScopesCommand struct {
	command.Meta

	// Stdout is where the JSON report is written. Nil writes to the
	// process's standard output.
	Stdout io.Writer

	// Getenv and ReadFile read the environment and the config file. Nil
	// uses os.Getenv and os.ReadFile.
	Getenv   func(string) string
	ReadFile func(string) ([]byte, error)

	configPath string
	key        string
	format     string
	flags      *flag.FlagSet
}

// keyScopes is one key of the JSON output of the scopes command.
type keyScopes struct {
	Key    string   `json:"key"`
	Audit  bool     `json:"audit"`
	Scopes []string `json:"scopes"`
}

// Name returns the command name.
func (c *ScopesCommand) Name() string {
	return "scopes"
}

// Synopsis returns a one-line description.
func (c *ScopesCommand) Synopsis() string {
	return "Prints the DigitalOcean token scopes each key needs"
}

// Help returns the command help.
func (c *ScopesCommand) Help() string {
	return command.CommandHelp(c)
}

// Examples returns example invocations.
func (c *ScopesCommand) Examples() []command.Example {
	return []command.Example{
		{
			Description: "Prints the scopes for every key in digitalocean-proxy.yml",
			Command:     fmt.Sprintf("%s %s", c.AppName(), c.Name()),
		},
		{
			Description: "Prints the scopes for one key",
			Command:     fmt.Sprintf("%s %s --key agent-1", c.AppName(), c.Name()),
		},
		{
			Description: "Prints the scopes as JSON",
			Command:     fmt.Sprintf("%s %s --format json", c.AppName(), c.Name()),
		},
	}
}

// Arguments returns the positional arguments, of which there are none.
func (c *ScopesCommand) Arguments() []command.Argument {
	return []command.Argument{}
}

// AutocompleteArgs returns the argument completions.
func (c *ScopesCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictNothing
}

// FlagSet returns the command's flags.
func (c *ScopesCommand) FlagSet() *flag.FlagSet {
	f := c.Meta.FlagSet(c.Name(), command.FlagSetClient)
	f.StringVar(&c.configPath, "config", DefaultConfigPath, "path to the YAML config file")
	f.StringVar(&c.key, "key", "", "only print the scopes of the key with this name")
	f.StringVar(&c.format, "format", FormatText, "output format: text or json")
	c.flags = f
	return f
}

// AutocompleteFlags returns the flag completions.
func (c *ScopesCommand) AutocompleteFlags() complete.Flags {
	return command.MergeAutocompleteFlags(
		c.Meta.AutocompleteFlags(command.FlagSetClient),
		complete.Flags{
			"--config": complete.PredictFiles("*.yml"),
			"--key":    complete.PredictAnything,
			"--format": complete.PredictSet(FormatText, FormatJSON),
		},
	)
}

// Run prints the scopes.
func (c *ScopesCommand) Run(args []string) int {
	return command.Execute(c, args, func(_ map[string]command.Argument) error {
		if c.format != FormatText && c.format != FormatJSON {
			return command.NewUsageError("invalid --format %q: use %s or %s", c.format, FormatText, FormatJSON)
		}
		getenv := c.Getenv
		if getenv == nil {
			getenv = os.Getenv
		}
		readFile := c.ReadFile
		if readFile == nil {
			readFile = os.ReadFile
		}
		explicit := c.flags != nil && c.flags.Changed("config")
		data, source, err := ReadConfig(getenv, readFile, c.configPath, explicit)
		if err != nil {
			return err
		}
		cfg, err := config.Parse(data)
		if err != nil {
			return invalidConfig(source, err)
		}

		var keys []keyScopes
		for _, k := range cfg.Keys {
			if c.key != "" && k.Name != c.key {
				continue
			}
			keys = append(keys, keyScopes{Key: k.Name, Audit: k.Audit, Scopes: policy.Scopes(k)})
		}
		if len(keys) == 0 {
			return command.NewUsageError("%s has no key named %q", source, c.key)
		}

		for _, k := range keys {
			if k.Audit {
				c.Ui.Warn(auditScopesWarning(k.Key))
			}
		}
		if c.format == FormatJSON {
			return c.writeJSON(keys)
		}
		for i, k := range keys {
			if i > 0 {
				c.Ui.Output("")
			}
			c.Ui.Output(scopesBlock(k.Key, k.Scopes))
		}
		return nil
	})
}

func (c *ScopesCommand) writeJSON(keys []keyScopes) error {
	out := c.Stdout
	if out == nil {
		out = os.Stdout
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(keys); err != nil {
		return fmt.Errorf("writing the scopes: %w", err)
	}
	return nil
}

// scopesBlock renders the scopes of one key, one per line under its name.
func scopesBlock(key string, scopes []string) string {
	out := key + ":"
	for _, scope := range scopes {
		out += "\n  " + scope
	}
	return out
}

// auditScopesWarning says why the scopes of an audit key are not exact.
func auditScopesWarning(key string) string {
	return fmt.Sprintf("key %q is in audit mode: requests outside its policy are forwarded, and DigitalOcean refuses the ones that need a scope not listed here", key)
}
