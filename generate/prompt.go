// Package generate builds a digitalocean-proxy config by asking questions.
package generate

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Asker is the part of a terminal the generator uses. cli.Ui satisfies it.
type Asker interface {
	// Ask prints a question and returns the answer.
	Ask(query string) (string, error)
	// Output prints a message.
	Output(message string)
	// Warn prints a warning.
	Warn(message string)
}

// prompter asks typed questions and asks again until the answer is valid.
type prompter struct {
	ui Asker
}

// ask prints a question with its default and returns the trimmed answer, or
// the default when the answer is empty.
func (p *prompter) ask(label, def string) (string, error) {
	query := label
	if def != "" {
		query += " [" + def + "]"
	}
	answer, err := p.ui.Ask(query + ":")
	if err != nil {
		return "", err
	}
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return def, nil
	}
	return answer, nil
}

// retry says why an answer was refused.
func (p *prompter) retry(reason string) {
	p.ui.Output("  " + reason)
}

// text asks for one value. An empty answer is returned as "" when optional,
// and asked again otherwise. help, when set, runs on an answer of "?".
func (p *prompter) text(label, def string, optional bool, check func(string) error, help func()) (string, error) {
	for {
		answer, err := p.ask(label, def)
		if err != nil {
			return "", err
		}
		if answer == "?" && help != nil {
			help()
			continue
		}
		if answer == "" {
			if optional {
				return "", nil
			}
			p.retry("A value is required.")
			continue
		}
		if check != nil {
			if err := check(answer); err != nil {
				p.retry(sentence(err))
				continue
			}
		}
		return answer, nil
	}
}

// integer asks for a whole number of at least minimum.
func (p *prompter) integer(label string, minimum int) (int, error) {
	n, err := p.optInteger(label, minimum, false)
	if err != nil {
		return 0, err
	}
	return *n, nil
}

// optInteger asks for a whole number of at least minimum. An empty answer
// returns nil when optional.
func (p *prompter) optInteger(label string, minimum int, optional bool) (*int, error) {
	var n int
	answer, err := p.text(label, "", optional, func(answer string) error {
		parsed, err := parseInt(answer, minimum)
		n = parsed
		return err
	}, nil)
	if err != nil || answer == "" {
		return nil, err
	}
	return &n, nil
}

func parseInt(answer string, minimum int) (int, error) {
	n, err := strconv.Atoi(answer)
	if err != nil {
		return 0, fmt.Errorf("%q is not a whole number", answer)
	}
	if n < minimum {
		return 0, fmt.Errorf("must be at least %d", minimum)
	}
	return n, nil
}

// optAmount asks for a number greater than 0. An empty answer returns nil.
func (p *prompter) optAmount(label string) (*float64, error) {
	var v float64
	answer, err := p.text(label, "", true, func(answer string) error {
		parsed, err := strconv.ParseFloat(answer, 64)
		if err != nil {
			return fmt.Errorf("%q is not a number", answer)
		}
		if parsed <= 0 {
			return errors.New("must be greater than 0")
		}
		v = parsed
		return nil
	}, nil)
	if err != nil || answer == "" {
		return nil, err
	}
	return &v, nil
}

// yesNo asks a yes or no question.
func (p *prompter) yesNo(label string, def bool) (bool, error) {
	hint := "y/N"
	if def {
		hint = "Y/n"
	}
	for {
		answer, err := p.ui.Ask(label + " [" + hint + "]:")
		if err != nil {
			return false, err
		}
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "":
			return def, nil
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
		p.retry("Answer y or n.")
	}
}

// choice asks for one of options.
func (p *prompter) choice(label string, options []string, def string) (string, error) {
	return p.text(label+" ("+strings.Join(options, " or ")+")", def, false, func(answer string) error {
		for _, option := range options {
			if answer == option {
				return nil
			}
		}
		return fmt.Errorf("%q is not one of %s", answer, strings.Join(options, ", "))
	}, nil)
}

// list asks for values separated by commas or spaces. An empty answer
// returns nil when optional. Every value must pass check.
func (p *prompter) list(label string, optional bool, check func(string) error, help func()) ([]string, error) {
	for {
		answer, err := p.ask(label, "")
		if err != nil {
			return nil, err
		}
		if answer == "?" && help != nil {
			help()
			continue
		}
		items := splitList(answer)
		if len(items) == 0 {
			if optional {
				return nil, nil
			}
			p.retry("At least one value is required.")
			continue
		}
		if err := each(items, check); err != nil {
			p.retry(sentence(err))
			continue
		}
		return items, nil
	}
}

func each(items []string, check func(string) error) error {
	if check == nil {
		return nil
	}
	for _, item := range items {
		if err := check(item); err != nil {
			return err
		}
	}
	return nil
}

// splitList splits on commas and spaces and drops repeats.
func splitList(answer string) []string {
	seen := map[string]bool{}
	var out []string
	for _, item := range strings.FieldsFunc(answer, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	return out
}

// sentence renders an error as a sentence.
func sentence(err error) string {
	text := err.Error()
	if text == "" {
		return text
	}
	text = strings.ToUpper(text[:1]) + text[1:]
	if !strings.HasSuffix(text, ".") && !strings.HasSuffix(text, "?") {
		text += "."
	}
	return text
}

// Confirm asks a yes or no question on ui.
func Confirm(ui Asker, label string, def bool) (bool, error) {
	return (&prompter{ui: ui}).yesNo(label, def)
}

// Choose asks for one of options on ui.
func Choose(ui Asker, label string, options []string, def string) (string, error) {
	return (&prompter{ui: ui}).choice(label, options, def)
}
