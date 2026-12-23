package domain

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
)

// maxAliasBytes is how much a document may grow to once its aliases are
// written out. Real files reuse a block or two.
const maxAliasBytes = 4 << 20

// UnmarshalYAML is yaml.Unmarshal for files somebody else may have written:
// it refuses a small document whose aliases (*name) stand for a huge one.
func UnmarshalYAML(raw []byte, v any) error {
	if err := checkAliases(raw); err != nil {
		return err
	}
	return yaml.Unmarshal(raw, v)
}

// YAMLToJSON is yaml.YAMLToJSON with the same check.
func YAMLToJSON(raw []byte) ([]byte, error) {
	if err := checkAliases(raw); err != nil {
		return nil, err
	}
	return yaml.YAMLToJSON(raw)
}

func checkAliases(raw []byte) error {
	if !bytes.ContainsRune(raw, '&') || !bytes.ContainsRune(raw, '*') {
		return nil // no anchor or no alias: nothing to write out
	}
	file, err := parser.ParseBytes(raw, 0)
	if err != nil {
		return nil // the caller's own parse says what is wrong
	}
	sizes := map[string]int{}
	for _, doc := range file.Docs {
		n, err := writtenOut(doc.Body, sizes)
		if err != nil {
			return err
		}
		if n > maxAliasBytes {
			return errors.New("its YAML aliases (*name) stand for far more text than the file holds; write the values out")
		}
	}
	return nil
}

// writtenOut is the size of a node with its aliases replaced, capped just
// above the limit. sizes holds the anchors met so far.
func writtenOut(n ast.Node, sizes map[string]int) (int, error) {
	total := 1
	add := func(nodes ...ast.Node) error {
		for _, c := range nodes {
			size, err := writtenOut(c, sizes)
			if err != nil {
				return err
			}
			total = min(total+size, maxAliasBytes+1)
		}
		return nil
	}
	var err error
	switch n := n.(type) {
	case nil:
	case *ast.MappingNode:
		for _, v := range n.Values {
			if err = add(v); err != nil {
				break
			}
		}
	case *ast.MappingValueNode:
		err = add(n.Key, n.Value)
	case *ast.SequenceNode:
		err = add(n.Values...)
	case *ast.TagNode:
		err = add(n.Value)
	case *ast.AnchorNode:
		if err = add(n.Value); err == nil {
			sizes[n.Name.String()] = total
		}
	case *ast.AliasNode:
		size, known := sizes[n.Value.String()]
		if !known {
			return 0, fmt.Errorf("its YAML alias *%s stands for nothing before it, or for itself", n.Value)
		}
		total = size
	default:
		total += len(n.String())
	}
	return min(total, maxAliasBytes+1), err
}
