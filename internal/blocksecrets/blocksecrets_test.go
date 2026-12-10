package blocksecrets_test

import (
	"strings"
	"testing"

	"github.com/hwanngo/touchstone/internal/blocksecrets"
	"github.com/hwanngo/touchstone/internal/hookio"
)

// Every key fixture below is assembled from fragments so this file does not itself contain a
// private-key header — the same constraint tests/hooks/block-secrets.test.sh works under,
// because the live guard denies any write whose content carries one, including this test.
const (
	dash5 = "-----"
	dash4 = "----"
	beg   = dash5 + "BEGIN"
	end   = dash5 + "END"
	pk    = "PRIVATE KEY"
	ppk   = "PuTTY-User-Key" + "-File-3:"
)

// The two rules deny with different messages, and which one fired is the only way to tell them
// apart from outside. These substrings are the fingerprints the tests assert on; the full
// strings are carried verbatim from hooks/block-secrets.sh and reviewed by eye, not frozen here.
const (
	pathRule    = ".env/secret file"
	contentRule = "looks like a private key"
)

// std is the standards location Decide interpolates; the real value comes from stdpath.Resolve.
const std = "standards"

// payload builds the Write-family payload hookio.Decode would have produced. One content field
// is a Write's .content (or an Edit's .new_string, or a NotebookEdit's .new_source); two are one
// MultiEdit call's .edits[].new_string, which is the shape a reassembled header needs.
func payload(path string, content []string) hookio.Payload {
	return hookio.Payload{ToolName: "Write", FilePath: path, Content: content}
}

// mustDeny asserts a deny and returns the reason, so a caller can assert WHICH rule fired.
func mustDeny(t *testing.T, path string, content ...string) string {
	t.Helper()
	reason, deny := blocksecrets.Decide(payload(path, content), std)
	if !deny {
		t.Fatalf("want deny, got allow")
	}
	if !strings.Contains(reason, std+"/practices/security.md") {
		t.Fatalf("reason does not route to the resolved standards path: %q", reason)
	}
	return reason
}

func mustAllow(t *testing.T, path string, content ...string) {
	t.Helper()
	if reason, deny := blocksecrets.Decide(payload(path, content), std); deny {
		t.Fatalf("want allow, got deny: %q", reason)
	}
}

func TestSecretPathDenies(t *testing.T) {
	if r := mustDeny(t, ".env", ""); !strings.Contains(r, pathRule) {
		t.Fatalf("want the secret-path rule, got %q", r)
	}
}

func TestExampleTemplateAllows(t *testing.T) {
	mustAllow(t, ".env.example", "API_KEY=changeme")
}

func TestPEMHeaderInContentDenies(t *testing.T) {
	body := beg + " RSA " + pk + dash5 + "\nAAAA\n" + end + " RSA " + pk + dash5
	if r := mustDeny(t, "notes.txt", body); !strings.Contains(r, contentRule) {
		t.Fatalf("want the private-key rule, got %q", r)
	}
}

// Only the BEGIN header was ever examined, so a whole key with a mangled BEGIN and an intact END
// footer walked straight through.
func TestPEMFooterOnlyDenies(t *testing.T) {
	body := dash5 + "BEGIN RSAXX\nMIIEowIBAAKCAQEAx7Vq9k2mQ==\n" + end + " RSA " + pk + dash5
	mustDeny(t, "deploy/key.pem", body)
}

// The RFC 4716 / ssh.com spelling: four dashes, a space around the label, and a digit in it.
func TestFourDashSSHComHeaderDenies(t *testing.T) {
	body := dash4 + " BEGIN SSH2 ENCRYPTED " + pk + " " + dash4 +
		"\nP2/56wAAAgIAAAAmZGwtbW9kcAAAA\n" +
		dash4 + " END SSH2 ENCRYPTED " + pk + " " + dash4
	mustDeny(t, "deploy/key.ssh2", body)
}

// One MultiEdit whose two edits reconstruct a header on disk while neither contains it. Joined
// with "\n" the halves never share a line; only the glued view can see it, and this row carries
// no END footer to fall back on.
func TestPEMSplitAcrossMultiEditDenies(t *testing.T) {
	mustDeny(t, "deploy/key.pem",
		dash5+"BEGIN RSA",
		" "+pk+dash5+"\nMIIEowIBAAKCAQEAx7Vq9k2mQ==")
}

// The defect hooks/block-secrets.sh records: the glued view was matched against the PEM pattern
// only, so a PuTTY magic line split across two edits reconstructed a real .ppk header on disk and
// was not caught — in the one place the second view exists to cover.
func TestPPKSplitAcrossMultiEditDenies(t *testing.T) {
	mustDeny(t, "deploy/key.ppk",
		"PuTTY-User-Key"+"-File-",
		"2: ssh-rsa\nEncryption: none\nPrivate-MAC: 5f3a")
}

// The newline-joined view is not false-positive insurance: it carries denies the glued view
// cannot see. Glued with nothing, a header that BEGAN the second edit lands mid-line, where `^`
// has nothing to anchor to; the newline join preserves the edit boundary the file will have.
// Neither row below carries an END footer, so the footer arm cannot rescue it either — each can
// only be caught by the "\n" view, which is what makes the glued view a second view and never a
// replacement. Without these two rows, deleting the newline join leaves every other row green.
func TestPEMAfterEditBoundaryDenies(t *testing.T) {
	mustDeny(t, "deploy/key.pem",
		"const banner = 'x';",
		beg+" RSA "+pk+dash5+"\nMIIEowIBAAKCAQEAx7Vq9k2mQ==")
}

func TestPPKAfterEditBoundaryDenies(t *testing.T) {
	mustDeny(t, "deploy/key.ppk",
		"const banner = 'x';",
		ppk+" ssh-rsa\nEncryption: none\nPrivate-MAC: 5f3a")
}

// Security documentation that quotes a header mid-sentence, inside backticks, must stay
// writable: a real key's header BEGINS a line.
func TestHeaderQuotedMidSentenceAllows(t *testing.T) {
	mustAllow(t, "docs/security.md",
		"If a file begins with `"+beg+" RSA "+pk+dash5+"` for example, it is a private key.\n")
	mustAllow(t, "docs/keys.md", "A putty key file starts with `"+ppk+" ssh-rsa`.")
}

// Crypto/TLS/SSH suites legitimately commit throwaway test keys under a fixtures directory.
func TestFixtureDirKeyAllows(t *testing.T) {
	body := beg + " RSA " + pk + dash5 + "\nMIIEowIBAAKCAQEAtestkeyonlyfortests==\n" +
		end + " RSA " + pk + dash5 + "\n"
	mustAllow(t, "tests/fixtures/throwaway_rsa_test_key.pem", body)
	mustAllow(t, "internal/testdata/key.pem", body)
}

// The exemption is a full path COMPONENT, never a substring.
func TestFixtureSubstringNotExempt(t *testing.T) {
	body := beg + " RSA " + pk + dash5 + "\nAAAA\n" + end + " RSA " + pk + dash5
	mustDeny(t, "src/fixtures_helper.go", body)
}

// The content exemption does not relax the .env-family PATH check: a fixtures/.env is still a
// real secret file, and it must deny with the PATH rule's message.
func TestFixtureDirEnvStillDenies(t *testing.T) {
	if r := mustDeny(t, "tests/fixtures/.env", ""); !strings.Contains(r, pathRule) {
		t.Fatalf("want the secret-path rule, got %q", r)
	}
}
