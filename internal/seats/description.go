package seats

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type descriptionText struct {
	characters int
	visible    bool
}

// Validate exact keys and types before serializing. The editor can omit default
// attributes and empty arrays; those differences must not advance the version.
func normalizeDescription(raw json.RawMessage) (json.RawMessage, error) {
	if raw == nil || string(raw) == "null" {
		return nil, nil
	}
	var doc map[string]any
	var text descriptionText
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&doc) != nil || doc["type"] != "doc" || !text.container(doc, 0) {
		return nil, errors.New("Use only paragraphs, bold, italic, underline and lists up to three levels deep in the description.")
	}
	if text.characters > 5000 {
		return nil, errors.New("Keep the description to 5,000 characters or fewer.")
	}
	if !text.visible {
		return nil, nil
	}
	return json.Marshal(doc)
}

func (text *descriptionText) container(node map[string]any, depth int) bool {
	kind := node["type"]
	children, ok := node["content"].([]any)
	if !ok {
		return len(node) == 1 && (kind == "paragraph" || kind == "doc")
	}
	// Every container has only type and content, except an ordered list.
	if len(node) != 2 && (len(node) != 3 || kind != "orderedList" || !normalizeListAttrs(node)) {
		return false
	}
	if len(children) == 0 {
		delete(node, "content")
		return kind == "paragraph" || kind == "doc"
	}
	if kind == "bulletList" || kind == "orderedList" {
		depth++
		if depth > 3 {
			return false
		}
	}
	for i, value := range children {
		child, _ := value.(map[string]any)
		switch kind {
		case "paragraph":
			if !text.inline(child) {
				return false
			}
			continue
		case "bulletList", "orderedList":
			if child["type"] != "listItem" {
				return false
			}
		case "doc", "listItem":
			if kind == "listItem" && i == 0 && child["type"] != "paragraph" {
				return false
			}
			switch child["type"] {
			case "paragraph", "bulletList", "orderedList":
			default:
				return false
			}
		}
		if !text.container(child, depth) {
			return false
		}
	}
	return true
}

func normalizeListAttrs(node map[string]any) bool {
	attrs, ok := node["attrs"].(map[string]any)
	if !ok {
		return false
	}
	for key, value := range attrs {
		switch key {
		case "start":
			number, _ := value.(json.Number)
			start, err := number.Int64()
			if err != nil || start < 1 || start > 9999 {
				return false
			}
			if start == 1 {
				delete(attrs, key)
			}
		case "type":
			if value != nil && value != "1" {
				return false
			}
			delete(attrs, key)
		default:
			return false
		}
	}
	if len(attrs) == 0 {
		delete(node, "attrs")
	}
	return true
}

func (text *descriptionText) inline(node map[string]any) bool {
	if node["type"] == "hardBreak" {
		return len(node) == 1
	}
	value, _ := node["text"].(string)
	if node["type"] != "text" || value == "" || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return false
	}
	text.characters += utf8.RuneCountInString(value)
	text.visible = text.visible || strings.TrimSpace(value) != ""
	if len(node) == 2 {
		return true
	}
	marks, ok := node["marks"].([]any)
	if len(node) != 3 || !ok || len(marks) > 3 {
		return false
	}
	if len(marks) == 0 {
		delete(node, "marks")
		return true
	}
	var ordered [3]any
	for _, value := range marks {
		mark, _ := value.(map[string]any)
		kind, _ := mark["type"].(string)
		i := slices.Index([]string{"bold", "italic", "underline"}, kind)
		if len(mark) != 1 || i < 0 || ordered[i] != nil {
			return false
		}
		ordered[i] = mark
	}
	marks = marks[:0]
	for _, mark := range ordered {
		if mark != nil {
			marks = append(marks, mark)
		}
	}
	return true
}
