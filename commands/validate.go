package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/josegonzalez/cli-skeleton/command"
	"github.com/posener/complete"
	flag "github.com/spf13/pflag"

	"github.com/josegonzalez/digitalocean-proxy/config"
)

// Output formats of the validate command.
const (
	FormatText = "text"
	FormatJSON = "json"
)

// ValidateCommand checks a config without starting the proxy.
type ValidateCommand struct {
	command.Meta

	// Stdout is where the JSON report is written. Nil writes to the
	// process's standard output.
	Stdout io.Writer

	// Getenv and ReadFile read the environment and the config file. Nil
	// uses os.Getenv and os.ReadFile.
	Getenv   func(string) string
	ReadFile func(string) ([]byte, error)

	configPath string
	env        bool
	format     string
	flags      *flag.FlagSet
}

// validateReport is the JSON output of the validate command.
type validateReport struct {
	Valid    bool            `json:"valid"`
	Problems config.Problems `json:"problems"`
}

// Name returns the command name.
func (c *ValidateCommand) Name() string {
	return "validate"
}

// Synopsis returns a one-line description.
func (c *ValidateCommand) Synopsis() string {
	return "Checks a config without starting the proxy"
}

// Help returns the command help.
func (c *ValidateCommand) Help() string {
	return command.CommandHelp(c)
}

// Examples returns example invocations.
func (c *ValidateCommand) Examples() []command.Example {
	return []command.Example{
		{
			Description: "Checks the config in digitalocean-proxy.yml",
			Command:     fmt.Sprintf("%s %s", c.AppName(), c.Name()),
		},
		{
			Description: "Checks another config file",
			Command:     fmt.Sprintf("%s %s --config /etc/digitalocean-proxy.yml", c.AppName(), c.Name()),
		},
		{
			Description: "Also checks the environment variables the keys name",
			Command:     fmt.Sprintf("%s %s --env", c.AppName(), c.Name()),
		},
		{
			Description: "Reports the problems as JSON",
			Command:     fmt.Sprintf("%s %s --format json", c.AppName(), c.Name()),
		},
	}
}

// Arguments returns the positional arguments, of which there are none.
func (c *ValidateCommand) Arguments() []command.Argument {
	return []command.Argument{}
}

// AutocompleteArgs returns the argument completions.
func (c *ValidateCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictNothing
}

// FlagSet returns the command's flags.
func (c *ValidateCommand) FlagSet() *flag.FlagSet {
	f := c.Meta.FlagSet(c.Name(), command.FlagSetClient)
	f.StringVar(&c.configPath, "config", DefaultConfigPath, "path to the YAML config file")
	f.BoolVar(&c.env, "env", false, "also check the environment variables the keys name")
	f.StringVar(&c.format, "format", FormatText, "output format: text or json")
	c.flags = f
	return f
}

// AutocompleteFlags returns the flag completions.
func (c *ValidateCommand) AutocompleteFlags() complete.Flags {
	return command.MergeAutocompleteFlags(
		c.Meta.AutocompleteFlags(command.FlagSetClient),
		complete.Flags{
			"--config": complete.PredictFiles("*.yml"),
			"--env":    complete.PredictNothing,
			"--format": complete.PredictSet(FormatText, FormatJSON),
		},
	)
}

// Run checks the config. It exits 0 when the config is valid and 1 when it
// is not.
func (c *ValidateCommand) Run(args []string) int {
	return command.Execute(c, args, func(_ map[string]command.Argument) error {
		if c.format != FormatText && c.format != FormatJSON {
			return command.NewUsageError("invalid --format %q: use %s or %s", c.format, FormatText, FormatJSON)
		}
		source, err := c.validate()
		var problems config.Problems
		if err != nil && !errors.As(err, &problems) {
			return err
		}
		if c.format == FormatJSON {
			return c.reportJSON(problems)
		}
		if len(problems) > 0 {
			return invalidConfig(source, problems)
		}
		c.Ui.Output(fmt.Sprintf("%s is valid", source))
		return nil
	})
}

// validate checks the config and returns where it came from. The error is a
// config.Problems when the config can't be read or is not valid.
func (c *ValidateCommand) validate() (string, error) {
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
		return "config", config.Problems{{Message: err.Error()}}
	}
	cfg, err := config.Parse(data)
	if err != nil {
		return source, err
	}
	if c.env {
		return source, cfg.ResolveEnv(getenv)
	}
	return source, nil
}

// reportJSON writes the report to stdout. An invalid config sets the exit
// code without printing anything else.
func (c *ValidateCommand) reportJSON(problems config.Problems) error {
	if problems == nil {
		problems = config.Problems{}
	}
	out := c.Stdout
	if out == nil {
		out = os.Stdout
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(validateReport{Valid: len(problems) == 0, Problems: problems}); err != nil {
		return fmt.Errorf("writing the report: %w", err)
	}
	if len(problems) > 0 {
		return &command.ExitStatus{Code: command.ExitCodeError}
	}
	return nil
}
