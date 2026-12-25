package commands

import (
	"fmt"
	"io"
	"os"

	"github.com/josegonzalez/cli-skeleton/command"
	"github.com/posener/complete"
	flag "github.com/spf13/pflag"

	"github.com/josegonzalez/digitalocean-proxy/config"
)

// SchemaCommand prints the JSON schema of the config.
type SchemaCommand struct {
	command.Meta

	// Stdout is where the schema is written. Nil writes to the process's
	// standard output.
	Stdout io.Writer

	output string
}

// Name returns the command name.
func (c *SchemaCommand) Name() string {
	return "schema"
}

// Synopsis returns a one-line description.
func (c *SchemaCommand) Synopsis() string {
	return "Prints the JSON schema of the config"
}

// Help returns the command help.
func (c *SchemaCommand) Help() string {
	return command.CommandHelp(c)
}

// Examples returns example invocations.
func (c *SchemaCommand) Examples() []command.Example {
	return []command.Example{
		{
			Description: "Prints the schema to stdout",
			Command:     fmt.Sprintf("%s %s", c.AppName(), c.Name()),
		},
		{
			Description: "Writes the schema to a file",
			Command:     fmt.Sprintf("%s %s --output schema.json", c.AppName(), c.Name()),
		},
	}
}

// Arguments returns the positional arguments, of which there are none.
func (c *SchemaCommand) Arguments() []command.Argument {
	return []command.Argument{}
}

// AutocompleteArgs returns the argument completions.
func (c *SchemaCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictNothing
}

// FlagSet returns the command's flags.
func (c *SchemaCommand) FlagSet() *flag.FlagSet {
	f := c.Meta.FlagSet(c.Name(), command.FlagSetClient)
	f.StringVar(&c.output, "output", "-", "path to write the schema to; - writes to stdout")
	return f
}

// AutocompleteFlags returns the flag completions.
func (c *SchemaCommand) AutocompleteFlags() complete.Flags {
	return command.MergeAutocompleteFlags(
		c.Meta.AutocompleteFlags(command.FlagSetClient),
		complete.Flags{"--output": complete.PredictFiles("*.json")},
	)
}

// Run prints the schema.
func (c *SchemaCommand) Run(args []string) int {
	return command.Execute(c, args, func(_ map[string]command.Argument) error {
		schema, err := config.Schema()
		if err != nil {
			return err
		}
		if c.output != "-" {
			if err := os.WriteFile(c.output, schema, 0o644); err != nil {
				return fmt.Errorf("writing the schema: %w", err)
			}
			return nil
		}
		out := c.Stdout
		if out == nil {
			out = os.Stdout
		}
		if _, err := out.Write(schema); err != nil {
			return fmt.Errorf("writing the schema: %w", err)
		}
		return nil
	})
}
