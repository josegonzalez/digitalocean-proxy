package generate

import (
	"bytes"
	"strconv"

	"gopkg.in/yaml.v3"
)

// str returns a string scalar. It is tagged as a string, so a value such as
// 123 or true is written quoted and stays a string.
func str(value string) *yaml.Node {
	n := &yaml.Node{}
	n.SetString(value)
	return n
}

// plain returns a scalar written as is, for numbers and booleans.
func plain(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Value: value}
}

func integer(value int) *yaml.Node {
	return plain(strconv.Itoa(value))
}

func amount(value float64) *yaml.Node {
	return plain(strconv.FormatFloat(value, 'f', -1, 64))
}

func boolean(value bool) *yaml.Node {
	return plain(strconv.FormatBool(value))
}

// strs returns a list of strings on one line.
func strs(values []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
	for _, value := range values {
		n.Content = append(n.Content, str(value))
	}
	return n
}

// mapping builds a map that keeps the order its fields were set in.
type mapping struct {
	node *yaml.Node
}

// newMap returns an empty map. A flow map is written on one line.
func newMap(flow bool) *mapping {
	n := &yaml.Node{Kind: yaml.MappingNode}
	if flow {
		n.Style = yaml.FlowStyle
	}
	return &mapping{node: n}
}

func (m *mapping) set(key string, value *yaml.Node) {
	m.node.Content = append(m.node.Content, str(key), value)
}

func (m *mapping) len() int {
	return len(m.node.Content) / 2
}

// setInt sets key when value is not nil.
func (m *mapping) setInt(key string, value *int) {
	if value != nil {
		m.set(key, integer(*value))
	}
}

// setStrs sets key when values is not empty.
func (m *mapping) setStrs(key string, values []string) {
	if len(values) > 0 {
		m.set(key, strs(values))
	}
}

// field returns the value of key in the map node, or nil.
func field(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

// encode writes a document with the indentation the example config uses.
func encode(doc *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
