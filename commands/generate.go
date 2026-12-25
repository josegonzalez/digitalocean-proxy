package commands

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/josegonzalez/cli-skeleton/command"
	"github.com/posener/complete"
	flag "github.com/spf13/pflag"

	"github.com/josegonzalez/digitalocean-proxy/config"
	"github.com/josegonzalez/digitalocean-proxy/generate"
	"github.com/josegonzalez/digitalocean-proxy/policy"
)

// What to do with a config file that already exists.
const (
	existingAdd       = "add"
	existingOverwrite = "overwrite"
	existingCancel    = "cancel"
)

// GenerateCommand writes a config by asking questions.
type GenerateCommand struct {
	command.Meta

	// CanPrompt reports whether the user can be asked questions. Nil uses
	// the Meta's check of the terminal and --no-input.
	CanPrompt func() bool

	// Getenv and ReadFile read the environment and the config file. Nil
	// uses os.Getenv and os.ReadFile.
	Getenv   func(string) string
	ReadFile func(string) ([]byte, error)

	// WriteFile writes the config. Nil replaces the file in one step and
	// keeps the mode of a file that exists.
	WriteFile func(path string, data []byte) error

	// HTTP is the client for lookups of DigitalOcean's lists, and
	// LookupTimeout how long each may take. Nil and zero use the defaults.
	HTTP          *http.Client
	LookupTimeout time.Duration

	configPath string
}

// Name returns the command name.
func (c *GenerateCommand) Name() string {
	return "generate"
}

// Synopsis returns a one-line description.
func (c *GenerateCommand) Synopsis() string {
	return "Writes a config by asking questions"
}

// Help returns the command help.
func (c *GenerateCommand) Help() string {
	return command.CommandHelp(c)
}

// Examples returns example invocations.
func (c *GenerateCommand) Examples() []command.Example {
	return []command.Example{
		{
			Description: "Writes digitalocean-proxy.yml, or adds a key to it",
			Command:     fmt.Sprintf("%s %s", c.AppName(), c.Name()),
		},
		{
			Description: "Writes another config file",
			Command:     fmt.Sprintf("%s %s --config /etc/digitalocean-proxy.yml", c.AppName(), c.Name()),
		},
	}
}

// Arguments returns the positional arguments, of which there are none.
func (c *GenerateCommand) Arguments() []command.Argument {
	return []command.Argument{}
}

// AutocompleteArgs returns the argument completions.
func (c *GenerateCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictNothing
}

// FlagSet returns the command's flags.
func (c *GenerateCommand) FlagSet() *flag.FlagSet {
	f := c.Meta.FlagSet(c.Name(), command.FlagSetClient)
	f.StringVar(&c.configPath, "config", DefaultConfigPath, "path of the YAML config file to write or add a key to")
	return f
}

// AutocompleteFlags returns the flag completions.
func (c *GenerateCommand) AutocompleteFlags() complete.Flags {
	return command.MergeAutocompleteFlags(
		c.Meta.AutocompleteFlags(command.FlagSetClient),
		complete.Flags{"--config": complete.PredictFiles("*.yml")},
	)
}

// Run asks the questions and writes the config.
func (c *GenerateCommand) Run(args []string) int {
	return command.Execute(c, args, func(_ map[string]command.Argument) error {
		canPrompt := c.CanPrompt
		if canPrompt == nil {
			canPrompt = c.Meta.CanPrompt
		}
		if !canPrompt() {
			return command.NewUsageError("%s asks questions, so it needs a terminal and can't run with --no-input", c.Name())
		}
		if c.configPath == "" {
			return command.NewUsageError("--config is empty")
		}
		getenv := c.Getenv
		if getenv == nil {
			getenv = os.Getenv
		}
		if getenv(ConfigEnv) != "" {
			c.Ui.Warn(fmt.Sprintf("%s is set: server reads the config from it and not from %s. Unset it before running the validate command printed at the end.", ConfigEnv, c.configPath))
		}

		existing, proceed, err := c.existing()
		if err != nil || !proceed {
			return err
		}
		result, err := generate.Run(c.Context, generate.Options{
			UI:       c.Ui,
			Existing: existing,
			Getenv:   getenv,
			HTTP:     c.HTTP,
			Timeout:  c.LookupTimeout,
		})
		if err != nil {
			return invalidConfig("the generated config", err)
		}

		c.Ui.Output("")
		c.Ui.Output(strings.TrimRight(string(result.YAML), "\n"))
		c.Ui.Output("")
		write, err := generate.Confirm(c.Ui, fmt.Sprintf("Write this to %s?", c.configPath), false)
		if err != nil {
			return err
		}
		if !write {
			c.Ui.Output("Nothing was written.")
			return nil
		}
		writeFile := c.WriteFile
		if writeFile == nil {
			writeFile = WriteFileAtomic
		}
		if err := writeFile(c.configPath, result.YAML); err != nil {
			return fmt.Errorf("writing the config: %w", err)
		}
		c.report(result)
		return nil
	})
}

// existing returns the config to add keys to, or nil to write a new one.
// proceed is false when the user cancelled.
func (c *GenerateCommand) existing() (data []byte, proceed bool, err error) {
	readFile := c.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	data, err = readFile(c.configPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("reading config: %w", err)
	}

	options := []string{existingAdd, existingOverwrite, existingCancel}
	def := existingAdd
	if _, err := config.Parse(data); err != nil {
		// Keys can't be added to a config that does not load.
		c.Ui.Warn(invalidConfig(c.configPath, err).Error())
		options, def = options[1:], existingCancel
	}
	answer, err := generate.Choose(c.Ui, fmt.Sprintf("%s exists. What now", c.configPath), options, def)
	if err != nil {
		return nil, false, err
	}
	switch answer {
	case existingAdd:
		return data, true, nil
	case existingOverwrite:
		return nil, true, nil
	}
	c.Ui.Output("Nothing was written.")
	return nil, false, nil
}

// report prints what each new key needs: the scopes of its DigitalOcean
// token and the environment variables to set.
func (c *GenerateCommand) report(result *generate.Result) {
	c.Ui.Output(fmt.Sprintf("Wrote %s.", c.configPath))
	byName := map[string]*config.Key{}
	for _, k := range result.Config.Keys {
		byName[k.Name] = k
	}
	for _, added := range result.Keys {
		k := byName[added.Name]
		c.Ui.Output("")
		c.Ui.Output(fmt.Sprintf("Scopes for the DigitalOcean token of %s", scopesBlock(k.Name, policy.Scopes(k))))
		if k.Audit {
			c.Ui.Warn(auditScopesWarning(k.Name))
		}
		c.Ui.Output(fmt.Sprintf("Environment variables to set for %s:", k.Name))
		c.Ui.Output(fmt.Sprintf("  %s  the value the agent sends as its token", added.KeyEnv))
		c.Ui.Output(fmt.Sprintf("  %s  the DigitalOcean token with the scopes above", added.TokenEnv))
	}
	c.Ui.Output("")
	c.Ui.Output("Check the config with:")
	c.Ui.Output(fmt.Sprintf("  %s validate --config %s", c.AppName(), c.configPath))
}

// WriteFileAtomic writes data to path by writing a file next to it and
// renaming that over path, so a failed write leaves the old file whole. It
// keeps the mode of a file that exists and uses 0644 for a new one.
func WriteFileAtomic(path string, data []byte) error {
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
