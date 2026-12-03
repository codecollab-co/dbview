package ai

import (
	"encoding/json"
	"fmt"
)

// wireBlock is the stored shape of a Block. One flat struct keeps the JSON
// stable and readable; the type field says which fields count.
type wireBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	Signature string          `json:"signature,omitempty"`
	Redacted  string          `json:"redacted,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"toolUseId,omitempty"`
	IsError   bool            `json:"isError,omitempty"`
}

// MarshalBlocks encodes blocks for storage.
func MarshalBlocks(blocks []Block) ([]byte, error) {
	out := make([]wireBlock, 0, len(blocks))
	for _, b := range blocks {
		switch v := b.(type) {
		case TextBlock:
			out = append(out, wireBlock{Type: "text", Text: v.Text})
		case ThinkingBlock:
			out = append(out, wireBlock{Type: "thinking", Text: v.Text, Signature: v.Signature, Redacted: v.RedactedData})
		case ToolUseBlock:
			out = append(out, wireBlock{Type: "tool_use", ID: v.ID, Name: v.Name, Input: v.Input, Signature: v.Signature})
		case ToolResultBlock:
			out = append(out, wireBlock{Type: "tool_result", ToolUseID: v.ToolUseID, Text: v.Content, IsError: v.IsError})
		default:
			return nil, fmt.Errorf("unknown block type %T", b)
		}
	}
	return json.Marshal(out)
}

// UnmarshalBlocks decodes blocks written by MarshalBlocks.
func UnmarshalBlocks(data []byte) ([]Block, error) {
	var in []wireBlock
	if err := json.Unmarshal(data, &in); err != nil {
		return nil, err
	}
	out := make([]Block, 0, len(in))
	for _, w := range in {
		switch w.Type {
		case "text":
			out = append(out, TextBlock{Text: w.Text})
		case "thinking":
			out = append(out, ThinkingBlock{Text: w.Text, Signature: w.Signature, RedactedData: w.Redacted})
		case "tool_use":
			out = append(out, ToolUseBlock{ID: w.ID, Name: w.Name, Input: w.Input, Signature: w.Signature})
		case "tool_result":
			out = append(out, ToolResultBlock{ToolUseID: w.ToolUseID, Content: w.Text, IsError: w.IsError})
		default:
			return nil, fmt.Errorf("unknown block type %q", w.Type)
		}
	}
	return out, nil
}

// BlocksText is the searchable text of blocks: text, tool calls and results.
func BlocksText(blocks []Block) string {
	var out string
	for _, b := range blocks {
		switch v := b.(type) {
		case TextBlock:
			out += v.Text + "\n"
		case ToolUseBlock:
			out += v.Name + " " + string(v.Input) + "\n"
		case ToolResultBlock:
			out += v.Content + "\n"
		}
	}
	return out
}
