// Package commands holds the digitalocean-proxy cli commands.
package commands

import (
	"context"
	"errors"
	"fmt"
	stdlog "log"
	"os"

	"github.com/josegonzalez/cli-skeleton/command"
	"github.com/josegonzalez/service-skeleton/server"
	"github.com/posener/complete"
	"github.com/rs/zerolog/log"
	flag "github.com/spf13/pflag"

	"github.com/josegonzalez/digitalocean-proxy/config"
	"github.com/josegonzalez/digitalocean-proxy/proxy"
)

// ConfigEnv is the environment variable that can hold the YAML config.
const ConfigEnv = "DIGITALOCEAN_PROXY_CONFIG"

// DefaultConfigPath is the config file read when nothing else is given.
const DefaultConfigPath = "digitalocean-proxy.yml"

func init() {
	log.Logger = server.DefaultLogger()
	stdlog.SetFlags(0)
	stdlog.SetOutput(log.Logger)
}

// ServerCommand runs the proxy.
type ServerCommand struct {
	command.Meta

	configPath string
	flags      *flag.FlagSet
}

// Name returns the command name.
func (c *ServerCommand) Name() string {
	return "server"
}

// Synopsis returns a one-line description.
func (c *ServerCommand) Synopsis() string {
	return "Runs the proxy"
}

// Help returns the command help.
func (c *ServerCommand) Help() string {
	return command.CommandHelp(c)
}

// Examples returns example invocations.
func (c *ServerCommand) Examples() []command.Example {
	return []command.Example{
		{
			Description: "Starts the proxy with the config in digitalocean-proxy.yml",
			Command:     fmt.Sprintf("%s %s", c.AppName(), c.Name()),
		},
		{
			Description: "Starts the proxy with another config file",
			Command:     fmt.Sprintf("%s %s --config /etc/digitalocean-proxy.yml", c.AppName(), c.Name()),
		},
	}
}

// Arguments returns the positional arguments, of which there are none.
func (c *ServerCommand) Arguments() []command.Argument {
	return []command.Argument{}
}

// AutocompleteArgs returns the argument completions.
func (c *ServerCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictNothing
}

// FlagSet returns the command's flags.
func (c *ServerCommand) FlagSet() *flag.FlagSet {
	f := c.Meta.FlagSet(c.Name(), command.FlagSetClient)
	f.StringVar(&c.configPath, "config", DefaultConfigPath, "path to the YAML config file")
	c.flags = f
	return f
}

// AutocompleteFlags returns the flag completions.
func (c *ServerCommand) AutocompleteFlags() complete.Flags {
	return command.MergeAutocompleteFlags(
		c.Meta.AutocompleteFlags(command.FlagSetClient),
		complete.Flags{"--config": complete.PredictFiles("*.yml")},
	)
}

// Run starts the proxy.
func (c *ServerCommand) Run(args []string) int {
	return command.Execute(c, args, func(_ map[string]command.Argument) error {
		explicit := c.flags != nil && c.flags.Changed("config")
		cfg, err := LoadConfig(os.Getenv, os.ReadFile, c.configPath, explicit)
		if err != nil {
			return err
		}
		return runServer(c.Context, cfg)
	})
}

// ReadConfig returns the YAML config and where it came from. It is the value
// of the DIGITALOCEAN_PROXY_CONFIG environment variable when that is set and
// not empty, and the contents of the config file otherwise. Setting the
// variable and passing --config explicitly is an error.
func ReadConfig(getenv func(string) string, readFile func(string) ([]byte, error), path string, explicit bool) (data []byte, source string, err error) {
	if inline := getenv(ConfigEnv); inline != "" {
		if explicit {
			return nil, "", fmt.Errorf("both %s and --config are set, use only one", ConfigEnv)
		}
		return []byte(inline), ConfigEnv, nil
	}
	if path == "" {
		return nil, "", errors.New("--config is empty")
	}
	data, err = readFile(path)
	if err != nil {
		return nil, "", fmt.Errorf("reading config: %w", err)
	}
	return data, path, nil
}

// LoadConfig reads the config as ReadConfig does, validates it and resolves
// the environment variables its keys name.
func LoadConfig(getenv func(string) string, readFile func(string) ([]byte, error), path string, explicit bool) (*config.Config, error) {
	data, source, err := ReadConfig(getenv, readFile, path, explicit)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(data, getenv)
	if err != nil {
		return nil, invalidConfig(source, err)
	}
	return cfg, nil
}

// invalidConfig turns the problems of a config into an error that prints one
// problem per line under a header naming the config.
func invalidConfig(source string, err error) error {
	var problems config.Problems
	if !errors.As(err, &problems) {
		return fmt.Errorf("%s: %w", source, err)
	}
	multi := command.NewMultiError(fmt.Sprintf("%s is not valid:", source))
	for _, problem := range problems {
		multi.Append(errors.New(problem.String()))
	}
	return multi
}

func runServer(ctx context.Context, cfg *config.Config) error {
	server.InitializeLogging()
	for _, key := range cfg.Keys {
		if key.Audit {
			log.Warn().Str("key", key.Name).Msg("audit mode: requests outside the policy are logged and forwarded")
		}
	}
	r := server.GetServer()
	proxy.New(cfg).Register(r)
	return server.StartServerWithContext(ctx, r)
}
