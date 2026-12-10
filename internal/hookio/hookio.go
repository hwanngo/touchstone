// Package hookio is the payload codec every touchstone-hook subcommand reads and writes through.
//
// Claude Code hands a PreToolUse hook one JSON object on stdin and reads the decision from
// stdout. Allow is expressed as writing nothing, so there is deliberately no Allow function:
// a guard that has nothing to say must stay silent, and exit 0 either way.
package hookio

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
)

// Payload is the part of a PreToolUse payload the guards inspect. A field the payload does not
// carry decodes to its zero value, so a guard handed another tool's payload sees an empty
// Command and allows.
//
// THE DECODE BELOW IS LENIENT FIELD BY FIELD, AND TIGHTENING IT REOPENS A SILENT ALLOW. The bash
// hooks read each field with its OWN `jq` expression (hooks/guard-bash.sh:101,
// hooks/block-secrets.sh:33-49), so a field with the wrong JSON type can only ever empty THAT
// field. An earlier revision here decoded the whole payload into a typed struct in one call, so
// any ill-typed field anywhere — including a SIBLING field the guard about to run never reads —
// failed the decode, and the caller failed open for the whole call. Measured against the live
// bash hooks: `{"tool_input":{"command":"git push --force origin main","file_path":123}}` is a
// bash `deny` that this port allowed, and a second JSON value on stdin was an allow with EMPTY
// STDOUT, which is the one answer that is always wrong.
//
// So: every field is read as a json.RawMessage and extracted on its own, a tool_input that is not
// an object yields no fields rather than an error, and a stream of several JSON values is read to
// the end the way `jq` reads it. Replacing any of that with a typed field or a single
// json.Unmarshal turns one wrongly-typed byte into a guard that is off and says nothing.
// internal/hookio's tests carry one row per measured shape; keep them.
type Payload struct {
	Command      string
	FilePath     string
	NotebookPath string
	// Content holds every non-null .tool_input.content, .new_string, .new_source and
	// .edits[].new_string, in that order — the order block-secrets.sh's jq expression builds its
	// views in, so a scan over Content sees the same bytes the bash guard saw.
	Content []string
}

// rawPayload and rawInput are two layers of json.RawMessage rather than typed fields, so that a
// field is only ever parsed by the code that reads it. `tool_name` is deliberately absent: no
// guard examines the tool name (the .claude/settings.json matcher decides which calls reach
// which guard, exactly as in the bash hooks), so a field for it would be nothing but one more
// way for an ill-typed value to break an unrelated decode.
type rawPayload struct {
	ToolInput json.RawMessage `json:"tool_input"`
}

type rawInput struct {
	Command      json.RawMessage `json:"command"`
	FilePath     json.RawMessage `json:"file_path"`
	NotebookPath json.RawMessage `json:"notebook_path"`
	Content      json.RawMessage `json:"content"`
	NewString    json.RawMessage `json:"new_string"`
	NewSource    json.RawMessage `json:"new_source"`
	Edits        json.RawMessage `json:"edits"`
}

// Decode reads every JSON value r carries, as `jq` does, and merges them into one Payload.
// Nothing but an input whose FIRST value will not parse is an error; callers fail open on that.
//
// The loop is parity, not tolerance for its own sake. The bash hooks pipe stdin through `jq -r`,
// which prints ONE LINE PER VALUE in its input and keeps going, so
// `{…"echo a"…}{…"git push --force origin main"…}` reaches the bash guard as a two-line command
// and denies. Reading the first value and ignoring the rest allowed it in silence. A parse error
// partway through the stream is not an error either: `jq` has already printed the values it read
// before failing, its stderr is discarded by the hooks, and the exit status is never tested — so
// the bash guard decides on the prefix, and so does this.
func Decode(r io.Reader) (Payload, error) {
	dec := json.NewDecoder(skipBOM(r))
	var p Payload
	for values := 0; ; values++ {
		var raw rawPayload
		if err := dec.Decode(&raw); err != nil {
			if values == 0 {
				return Payload{}, err
			}
			return p, nil
		}
		p.merge(raw.ToolInput)
	}
}

// skipBOM drops a leading UTF-8 byte-order mark, which `jq` accepts and encoding/json rejects. A
// BOM in front of the payload was a bash `deny` this port answered with a notice (measured), i.e.
// one more framing difference able to switch the guard off.
func skipBOM(r io.Reader) io.Reader {
	buffered := bufio.NewReader(r)
	if head, err := buffered.Peek(3); err == nil && bytes.Equal(head, []byte{0xEF, 0xBB, 0xBF}) {
		_, _ = buffered.Discard(3)
	}
	return buffered
}

// merge folds one JSON value's .tool_input into p. A tool_input that is not an object carries no
// field any guard reads, so it contributes nothing and is NOT an error — `jq`'s "Cannot index
// number with string" goes to the hooks' discarded stderr and leaves them with an empty command,
// which allows.
//
// Scalar fields from several values are joined with "\n" because that is what the bash hooks end
// up holding: one `jq -r` line per value, captured in `$( )`. KNOWN LIMIT, measured direction: a
// multi-value payload whose values disagree about which key carries the write path (file_path in
// one, notebook_path in another) is merged per key here, while the bash's single
// `.file_path // .notebook_path` expression picks one key per value — and block-secrets' glued
// content view joins across values with "" here where the bash has a newline between them. Both
// can only ADD a denial on a payload no caller sends; neither can lose one.
func (p *Payload) merge(raw json.RawMessage) {
	var in rawInput
	if len(raw) == 0 || json.Unmarshal(raw, &in) != nil {
		return
	}
	appendLine(&p.Command, field(in.Command))
	appendLine(&p.FilePath, field(in.FilePath))
	appendLine(&p.NotebookPath, field(in.NotebookPath))
	p.add(in.Content)
	p.add(in.NewString)
	p.add(in.NewSource)
	var edits []json.RawMessage
	if json.Unmarshal(in.Edits, &edits) == nil {
		for _, e := range edits {
			var edit struct {
				NewString json.RawMessage `json:"new_string"`
			}
			if json.Unmarshal(e, &edit) == nil {
				p.add(edit.NewString)
			}
		}
	}
}

// appendLine adds one value's line to a scalar field, skipping an empty one. `jq -r '.x // empty'`
// prints nothing at all for an absent field, so an absent field adds no line and no newline.
func appendLine(dst *string, text string) {
	if text == "" {
		return
	}
	if *dst != "" {
		*dst += "\n"
	}
	*dst += text
}

// field extracts one scalar field the way `jq -r '.x // empty'` prints it: a string is its own
// text, a number or an object is its JSON text (`jq -r` prints those rather than failing), and
// absent, null and false are all empty — `//` is jq's alternative operator, whose left side is
// taken only when it is neither null nor false.
func field(v json.RawMessage) string {
	switch string(bytes.TrimSpace(v)) {
	case "", "null", "false":
		return ""
	}
	var s string
	if json.Unmarshal(v, &s) == nil {
		return s
	}
	return string(v)
}

// add appends one field's text, dropping absent and null values — but NOT false, which the bash
// guard's `map(select(. != null) | tostring)` keeps as the text "false".
//
// A non-string value is kept as its JSON text. That is near enough to jq's `tostring` for the
// matcher that reads it, not identical to it: `tostring` re-serializes compactly, while this
// keeps the bytes as written, so an object spelled `{ "a": 1 }` arrives here with its inner
// whitespace and from jq without it. Only the private-key and PuTTY patterns ever read Content,
// and neither can match or stop matching on that difference.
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
