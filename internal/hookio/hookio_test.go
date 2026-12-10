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
	if p.ToolName != "Bash" || p.Command != "git push" {
		t.Fatalf("got %+v", p)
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
