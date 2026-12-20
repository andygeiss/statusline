package render

import json "encoding/json/v2"

type textNode struct {
	Type     string         `json:"type"`
	Props    map[string]any `json:"props,omitempty"`
	Children []any          `json:"children"`
}

// CodexLine encodes the shared segments as a Codex statusline UI tree.
func CodexLine(in Input, opts Options) ([]byte, error) {
	var children []any
	appendSpan := func(s span) {
		if s.style.color == "" {
			children = append(children, s.text)
			return
		}
		props := map[string]any{"color": s.style.color}
		if s.style.bold {
			props["weight"] = "bold"
		}
		children = append(children, textNode{"text", props, []any{s.text}})
	}
	for i, segment := range segments(in, opts) {
		if i > 0 {
			appendSpan(span{separator, dim})
		}
		for _, s := range segment.spans {
			appendSpan(s)
		}
	}
	if len(children) == 0 {
		return []byte("null"), nil
	}
	// Codex owns the terminal width and adds an ellipsis when the line clips.
	return json.Marshal(textNode{"text", map[string]any{"maxLines": 1}, children})
}
