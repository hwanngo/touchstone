package hookio_test

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/hwanngo/touchstone/internal/hookio"
)

func decode(t *testing.T, s string) hookio.Payload {
	t.Helper()
	p, err := hookio.Decode(strings.NewReader(s))
	if err != nil {
		t.Fatalf("Decode(%q): %v", s, err)
	}
	return p
}

func TestDecodeBashCommand(t *testing.T) {
	p := decode(t, `{"tool_name":"Bash","tool_input":{"command":"git push"}}`)
	if p.Command != "git push" {
		t.Fatalf("got %+v", p)
	}
}

// EVERY ROW HERE IS A PAYLOAD SHAPE THE BASH HOOKS DECIDE ON AND AN EARLIER REVISION OF Decode
// THREW AWAY WHOLE. The bash hooks read each field with its own `jq` expression, so an ill-typed
// SIBLING field — one the guard about to run does not even read — could not switch the guard off
// there. Here it did: one `json.Decode` into a typed struct failed on the sibling and the caller
// failed open, and the last row failed open in SILENCE, which is the one answer that is always
// wrong. Measured against the live hooks on 2026-12-10: every row below is `deny` in bash.
//
// Want values are what `jq -r` would print for that field, not what a tidier rule would say: a
// number arrives as its digits because `jq -r` prints a number as text.
func TestDecodeIsLenientFieldByField(t *testing.T) {
	for _, tc := range []struct {
		name        string
		payload     string
		wantCommand string
		wantPath    string
	}{
		{
			"an ill-typed sibling file_path does not hide the command",
			`{"tool_input":{"command":"git push --force origin main","file_path":123}}`,
			"git push --force origin main", "123",
		},
		{
			"an ill-typed tool_name does not hide the command",
			`{"tool_name":5,"tool_input":{"command":"git push --force origin main"}}`,
			"git push --force origin main", "",
		},
		{
			"an ill-typed edits does not hide the path",
			`{"tool_input":{"file_path":".env","edits":{}}}`,
			"", ".env",
		},
		{
			"a leading UTF-8 BOM is skipped, as jq skips it",
			"\ufeff" + `{"tool_input":{"command":"git push --force origin main"}}`,
			"git push --force origin main", "",
		},
		{
			"a second JSON value in the stream is read too, as jq reads it",
			`{"tool_input":{"command":"echo a"}}{"tool_input":{"command":"git push --force origin main"}}`,
			"echo a\ngit push --force origin main", "",
		},
		{
			"trailing junk after the first value keeps what parsed, as jq does",
			`{"tool_input":{"command":"git push --force origin main"}}not json`,
			"git push --force origin main", "",
		},
		{
			"a non-object tool_input carries no fields and is not an error",
			`{"tool_input":5}`,
			"", "",
		},
		{
			"a false field is empty, because jq's // treats false as absent",
			`{"tool_input":{"command":false,"file_path":".env"}}`,
			"", ".env",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := decode(t, tc.payload)
			if p.Command != tc.wantCommand {
				t.Errorf("Command = %q, want %q", p.Command, tc.wantCommand)
			}
			if p.FilePath != tc.wantPath {
				t.Errorf("FilePath = %q, want %q", p.FilePath, tc.wantPath)
			}
		})
	}
}

// The stream merge joins with "\n" because that is what the bash hooks end up with: `jq -r`
// prints one line per JSON value in its input, and the hooks capture that in `$( )`. Pinned on
// the content list too, since block-secrets.sh's two views are built from the same output.
func TestDecodeStreamJoinsContentInOrder(t *testing.T) {
	p := decode(t, `{"tool_input":{"content":"a"}}{"tool_input":{"content":"b"}}`)
	if want := []string{"a", "b"}; !reflect.DeepEqual(p.Content, want) {
		t.Fatalf("Content = %q, want %q", p.Content, want)
	}
}

func TestDecodeMissingCommandIsEmpty(t *testing.T) {
	p := decode(t, `{"tool_name":"Bash","tool_input":{}}`)
	if p.Command != "" {
		t.Fatalf("Command = %q, want empty", p.Command)
	}
}

func TestDecodeMultiEditOrdersContent(t *testing.T) {
	p := decode(t, `{"tool_name":"MultiEdit","tool_input":{"edits":[{"new_string":"a"},{"new_string":null},{"new_string":"b"},{}]}}`)
	if want := []string{"a", "b"}; !reflect.DeepEqual(p.Content, want) {
		t.Fatalf("Content = %q, want %q", p.Content, want)
	}
}

func TestDecodeContentFieldOrder(t *testing.T) {
	p := decode(t, `{"tool_input":{"edits":[{"new_string":"e"}],"new_source":"s","new_string":"n","content":"c"}}`)
	if want := []string{"c", "n", "s", "e"}; !reflect.DeepEqual(p.Content, want) {
		t.Fatalf("Content = %q, want %q", p.Content, want)
	}
}

func TestDecodeNotebookPath(t *testing.T) {
	p := decode(t, `{"tool_name":"NotebookEdit","tool_input":{"notebook_path":"/a/b.ipynb","new_source":"x"}}`)
	if p.NotebookPath != "/a/b.ipynb" {
		t.Fatalf("NotebookPath = %q", p.NotebookPath)
	}
}

func TestDecodeMalformedJSONErrors(t *testing.T) {
	if _, err := hookio.Decode(strings.NewReader("{")); err == nil {
		t.Fatal("want error for malformed JSON")
	}
}

func TestDecodeWritePayloadHasNoCommand(t *testing.T) {
	p := decode(t, `{"tool_name":"Write","tool_input":{"file_path":"/x/.env","content":"K=v"}}`)
	if p.Command != "" || p.FilePath != "/x/.env" {
		t.Fatalf("got %+v", p)
	}
}

func TestDenyShapeIsExact(t *testing.T) {
	var b bytes.Buffer
	if err := hookio.Deny(&b, `no "quotes"`+"\n"); err != nil {
		t.Fatal(err)
	}
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"no \"quotes\"\n"}}`
	if got := strings.TrimSpace(b.String()); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestNoticeShape(t *testing.T) {
	var b bytes.Buffer
	if err := hookio.Notice(&b, "x"); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(b.String()); got != `{"systemMessage":"x"}` {
		t.Fatalf("got %s", got)
	}
}

func TestDenyDoesNotEscapeHTML(t *testing.T) {
	var b bytes.Buffer
	if err := hookio.Deny(&b, "a<b&c"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `"a<b&c"`) {
		t.Fatalf("got %s", b.String())
	}
}
