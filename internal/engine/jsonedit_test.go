package engine

import (
	"encoding/json"
	"strings"
	"testing"
)

// layouts are the ways people and programs write the same document.
var layouts = map[string]string{
	"two spaces":      "{\n  \"a\": 1,\n  \"list\": [\n    \"x\",\n    \"y\"\n  ],\n  \"in\": {\n    \"b\": \"}],\\\"\"\n  }\n}\n",
	"tabs, no end":    "{\n\t\"a\": 1,\n\t\"list\": [\"x\", \"y\"],\n\t\"in\": { \"b\": 2 }\n}",
	"one line":        `{"a":1,"list":["x","y"],"in":{"b":2}}`,
	"one line, loose": "{ \"a\": 1, \"list\": [ \"x\", \"y\" ], \"in\": { \"b\": 2 } }\r\n",
	"windows":         "{\r\n  \"a\": 1,\r\n  \"list\": [\"x\",\r\n    \"y\"],\r\n  \"in\": {\"b\": null}\r\n}\r\n",
	"comma first":     "{ \"a\": 1\n, \"list\": [ \"x\"\n  , \"y\" ]\n, \"in\": {\"b\": -1.5e3}\n}\n",
	"own rhythm":      "\n\n{\"a\"   :   1  ,\n\n\n\"list\":[\n\"x\"   ,\"y\"],     \"in\":{\"b\":[{\"c\":[]}]}}   ",
}

func TestJSONEdit_PuttingInAndTakingOutGivesTheSameBytes(t *testing.T) {
	for name, doc := range layouts {
		for what, edit := range map[string]struct {
			in  func([]byte) ([]byte, error)
			out func([]byte) ([]byte, error)
		}{
			"a key": {
				func(d []byte) ([]byte, error) { return setKey(d, []string{"new.key"}, "v & <w>") },
				func(d []byte) ([]byte, error) { return deleteKey(d, []string{"new.key"}) },
			},
			"a key inside": {
				func(d []byte) ([]byte, error) {
					return setKey(d, []string{"in", "new"}, map[string]any{"l": []any{1.0, "z"}})
				},
				func(d []byte) ([]byte, error) { return deleteKey(d, []string{"in", "new"}) },
			},
			"an object that isn't there": {
				func(d []byte) ([]byte, error) { return setKey(d, []string{"p", "q", "r"}, true) },
				func(d []byte) ([]byte, error) { return deleteKey(d, []string{"p"}) },
			},
			"a list entry": {
				func(d []byte) ([]byte, error) { return addItem(d, []string{"list"}, "n") },
				func(d []byte) ([]byte, error) { return deleteItem(d, []string{"list"}, 2) },
			},
			"another value": {
				func(d []byte) ([]byte, error) { return setKey(d, []string{"in"}, []any{"long", "list"}) },
				func(d []byte) ([]byte, error) { return setRaw(d, []string{"in"}, rawAt([]byte(doc), []string{"in"})) },
			},
		} {
			with, err := edit.in([]byte(doc))
			if err != nil || !json.Valid(with) || string(with) == doc {
				t.Errorf("%s, %s: %v\n%s", name, what, err, with)
				continue
			}
			back, err := edit.out(with)
			if err != nil || string(back) != doc {
				t.Errorf("%s, %s: %v\n%q, want\n%q (with it: %s)", name, what, err, back, doc, with)
			}
		}
	}
}

func TestJSONEdit_TakingOutAnyMemberLeavesTheRest(t *testing.T) {
	for name, doc := range layouts {
		for _, key := range []string{"a", "list", "in"} {
			got, err := deleteKey([]byte(doc), []string{key})
			var was, now map[string]any
			_ = json.Unmarshal([]byte(doc), &was)
			if err != nil || json.Unmarshal(got, &now) != nil {
				t.Errorf("%s without %s: %v\n%s", name, key, err, got)
				continue
			}
			delete(was, key)
			if !jsonEqual(string(got), was) || strings.HasSuffix(doc, "\n") != strings.HasSuffix(string(got), "\n") {
				t.Errorf("%s without %s:\n%s", name, key, got)
			}
		}
		for i, left := range []string{"y", "x"} {
			got, err := deleteItem([]byte(doc), []string{"list"}, i)
			if err != nil || !jsonEqual(rawAt(got, []string{"list"}), []any{left}) {
				t.Errorf("%s without entry %d: %v\n%s", name, i, err, got)
			}
		}
	}
}

func TestJSONEdit_LooksLikeTheRestOfTheFile(t *testing.T) {
	doc := []byte("{\n    \"a\": 1,\n    \"list\": [\n        \"x\"\n    ]\n}\n")
	doc, _ = addItem(doc, []string{"list"}, "y")
	doc, _ = setKey(doc, []string{"in", "b"}, []any{"z"})
	const want = "{\n    \"a\": 1,\n    \"list\": [\n        \"x\",\n        \"y\"\n    ],\n    \"in\": {\n        \"b\": [\n            \"z\"\n        ]\n    }\n}\n"
	if string(doc) != want {
		t.Errorf("got\n%s\nwant\n%s", doc, want)
	}
	if got, _ := setKey([]byte("{}\n"), []string{"a"}, 1); string(got) != "{\n  \"a\": 1\n}\n" {
		t.Errorf("an empty file: %q", got)
	}
}

func TestJSONEdit_RefusesWhatIsNoObject(t *testing.T) {
	if got, err := setKey([]byte(`{"a": 1}`), []string{"a", "b"}, 1); err == nil {
		t.Errorf("a key inside a number: %s", got)
	}
	if got, err := addItem([]byte(`{"a": {}}`), []string{"a"}, 1); err == nil {
		t.Errorf("an entry in an object: %s", got)
	}
	if got, _ := setKey([]byte(`{"a": 1, "a": 2}`), []string{"a"}, 3); string(got) != `{"a": 1, "a": 3}` {
		t.Errorf("a key that is there twice: %s", got)
	}
}
