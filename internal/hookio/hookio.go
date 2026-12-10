// Package hookio is the payload codec every touchstone-hook subcommand reads and writes through.
//
// Claude Code hands a PreToolUse hook one JSON object on stdin and reads the decision from
// stdout. Allow is expressed as writing nothing, so there is deliberately no Allow function:
// a guard that has nothing to say must stay silent, and exit 0 either way.
package hookio

import (
	"encoding/json"
	"io"
)

// Payload is the part of a PreToolUse payload the guards inspect. A field the payload does not
// carry decodes to its zero value, so a guard handed another tool's payload sees an empty
// Command and allows.
type Payload struct {
	ToolName     string
	Command      string
	FilePath     string
	NotebookPath string
	// Content holds every non-null .tool_input.content, .new_string, .new_source and
	// .edits[].new_string, in that order — the order block-secrets.sh's jq expression builds its
	// views in, so a scan over Content sees the same bytes the bash guard saw.
	Content []string
}

type rawPayload struct {
	ToolName  string `json:"tool_name"`
	ToolInput struct {
		Command      string            `json:"command"`
		FilePath     string            `json:"file_path"`
		NotebookPath string            `json:"notebook_path"`
		Content      json.RawMessage   `json:"content"`
		NewString    json.RawMessage   `json:"new_string"`
		NewSource    json.RawMessage   `json:"new_source"`
		Edits        []json.RawMessage `json:"edits"`
	} `json:"tool_input"`
}

// Decode reads one payload from r. A malformed payload is an error; callers fail open on it.
func Decode(r io.Reader) (Payload, error) {
	var raw rawPayload
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return Payload{}, err
	}
	in := raw.ToolInput
	p := Payload{
		ToolName:     raw.ToolName,
		Command:      in.Command,
		FilePath:     in.FilePath,
		NotebookPath: in.NotebookPath,
	}
	p.add(in.Content)
	p.add(in.NewString)
	p.add(in.NewSource)
	for _, e := range in.Edits {
		var edit struct {
			NewString json.RawMessage `json:"new_string"`
		}
		if json.Unmarshal(e, &edit) == nil {
			p.add(edit.NewString)
		}
	}
	return p, nil
}

// add appends one field's text, dropping absent and null values. A non-string value is kept as
// its JSON text, which is what jq's tostring does in the bash guard.
func (p *Payload) add(v json.RawMessage) {
	if len(v) == 0 || string(v) == "null" {
		return
	}
	var s string
	if json.Unmarshal(v, &s) == nil {
		p.Content = append(p.Content, s)
		return
	}
	p.Content = append(p.Content, string(v))
}

type denyOutput struct {
	HookSpecificOutput denyBody `json:"hookSpecificOutput"`
}

type denyBody struct {
	HookEventName            string `json:"hookEventName"`
	PermissionDecision       string `json:"permissionDecision"`
	PermissionDecisionReason string `json:"permissionDecisionReason"`
}

// Deny writes a PreToolUse deny decision. Built by marshalling a struct, not by concatenation,
// so a reason containing a quote or newline stays valid JSON.
func Deny(w io.Writer, reason string) error {
	return encode(w, denyOutput{denyBody{
		HookEventName:            "PreToolUse",
		PermissionDecision:       "deny",
		PermissionDecisionReason: reason,
	}})
}

// Notice writes a systemMessage: how a guard that cannot act says so instead of falling silent.
func Notice(w io.Writer, message string) error {
	return encode(w, struct {
		SystemMessage string `json:"systemMessage"`
	}{message})
}

// encode writes v as one JSON line without HTML escaping, so a reason naming `<` or `&` reads
// the way jq would have printed it.
func encode(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}
