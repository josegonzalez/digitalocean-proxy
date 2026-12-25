package config

import (
	"sort"
	"strings"
)

// Problem is one thing wrong with a config. Path is where it is, such as
// keys[0].firewalls.max, and is empty when the problem is not at one place.
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// String returns the problem as "path: message".
func (p Problem) String() string {
	if p.Path == "" {
		return p.Message
	}
	return p.Path + ": " + p.Message
}

// Problems is every problem found in a config. It is the error returned by
// Parse, ResolveEnv and Load when the config is not valid.
type Problems []Problem

// Error returns one line per problem.
func (p Problems) Error() string {
	lines := make([]string, len(p))
	for i, problem := range p {
		lines[i] = problem.String()
	}
	return strings.Join(lines, "\n")
}

// problems collects problems while a config is checked.
type problems struct {
	list Problems
}

func (p *problems) add(path, message string) {
	p.list = append(p.list, Problem{Path: path, Message: message})
}

// err returns the collected problems sorted by path, or nil without any.
func (p *problems) err() error {
	if len(p.list) == 0 {
		return nil
	}
	sort.SliceStable(p.list, func(a, b int) bool {
		if p.list[a].Path != p.list[b].Path {
			return p.list[a].Path < p.list[b].Path
		}
		return p.list[a].Message < p.list[b].Message
	})
	return p.list
}
