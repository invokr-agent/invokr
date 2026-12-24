package agentui

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// readableResult turns a tool's JSON result into indented "key: value" text and
// a short summary of its list, if it has one. JSON is YAML, so yaml.v3 parses it
// with the keys in order. Text that is not a JSON object comes back unchanged.
func readableResult(m message) (text, summary string) {
	text = strings.TrimSpace(m.toolOutput)
	if m.toolName == "read" || !strings.HasPrefix(text, "{") || len(text) > maxCodeBytes { // read shows a file as it is
		return m.toolOutput, ""
	}
	var doc yaml.Node
	if yaml.Unmarshal([]byte(text), &doc) != nil || len(doc.Content) != 1 || len(doc.Content[0].Content) == 0 {
		return m.toolOutput, ""
	}
	blockStyle(&doc)
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return m.toolOutput, ""
	}
	return string(out), listSummary(doc.Content[0].Content)
}

func blockStyle(node *yaml.Node) {
	node.Style = 0
	for _, child := range node.Content {
		blockStyle(child)
	}
}

// listSummary counts the first list among an object's fields, which alternate
// between key and value: "3 matches in 2 files", "no matches", "processes: 2".
func listSummary(fields []*yaml.Node) string {
	for i := 1; i < len(fields); i += 2 {
		if fields[i].Kind != yaml.SequenceNode {
			continue
		}
		name, count := fields[i-1].Value, len(fields[i].Content)
		files := map[string]bool{}
		for _, item := range fields[i].Content {
			files[fieldValue(item, "path")] = true
		}
		delete(files, "")
		switch {
		case name != "hits" && name != "results", name == "results" && count > 0 && len(files) == 0:
			return fmt.Sprintf("%s: %d", strings.ReplaceAll(name, "_", " "), count)
		case count == 0:
			return "no matches"
		case len(files) == 0:
			return plural(count, "match", "matches")
		}
		return plural(count, "match", "matches") + " in " + plural(len(files), "file", "files")
	}
	return ""
}

func plural(n int, one, many string) string {
	if n == 1 {
		many = one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func fieldValue(object *yaml.Node, key string) string {
	for i := 1; i < len(object.Content); i += 2 {
		if object.Content[i-1].Value == key {
			return object.Content[i].Value
		}
	}
	return ""
}
