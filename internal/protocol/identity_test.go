package protocol

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDecodeDeviceName(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"plain ascii", "Pixel 8 Pro", "Pixel 8 Pro"},
		{"real utf8 untouched", "Café", "Café"},
		{"decimal escapes", `Caf\195\169`, "Café"},
		{"leading decimal escape", `\195\169clair`, "éclair"},
		{"decimal escape mid-string", `T\195\169st`, "Tést"},
		{"truncated tail escape dropped", `Phone-\195`, "Phone-"},
		{"out of range kept", `val\999end`, `val\999end`},
		{"invalid escape kept", `back\slash`, `back\slash`},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DecodeDeviceName(tc.input); got != tc.want {
				t.Errorf("DecodeDeviceName(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestSanitizeDeviceName(t *testing.T) {
	if got := SanitizeDeviceName(`Caf\195\169`); got != "Café" {
		t.Errorf("escaped name not decoded: got %q", got)
	}
	if got := SanitizeDeviceName("Phone (Work); rm -rf"); got != "Phone Work rm -rf" {
		t.Errorf("injection chars not stripped: got %q", got)
	}
	// Shell metacharacters must not survive sanitization.
	for _, tc := range []struct{ in, want string }{
		{"`id`", "id"},
		{"${HOME}", "HOME"},
		{"$(whoami)", "whoami"},
		{"a|cat /etc/passwd", "acat etcpasswd"},
		{"a & rm", "a  rm"},
		{`back\slash`, "backslash"},
		{"a*b?c", "abc"},
	} {
		if got := SanitizeDeviceName(tc.in); got != tc.want {
			t.Errorf("SanitizeDeviceName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// Control characters (NUL, newlines, ESC, bidi overrides) are dropped.
	for _, in := range []string{
		"A\x00B",
		"Phone\nFAKE-INFO",
		"Phone\r\nspam",
		"\x1b]0;pwned\x07Phone",
		"ab\u202ec routine",
		"tab\there",
	} {
		got := SanitizeDeviceName(in)
		for _, r := range got {
			if r == 0 || r == '\n' || r == '\r' || r == '\x1b' || r == '\u202e' || r == '\t' {
				t.Errorf("SanitizeDeviceName(%q) keeps control rune: got %q", in, got)
			}
		}
		if !utf8.ValidString(got) {
			t.Errorf("SanitizeDeviceName(%q) invalid UTF-8: %q", in, got)
		}
	}
	// Multibyte truncation must preserve the 32-character protocol limit.
	long := strings.Repeat("Ö", 40)
	got := SanitizeDeviceName(long)
	if !utf8.ValidString(got) {
		t.Errorf("truncated name is invalid UTF-8: %q", got)
	}
	if n := len([]rune(got)); n != MaxDeviceNameLength {
		t.Errorf("expected %d Ö runes, got %d", MaxDeviceNameLength, n)
	}
}

func TestDisplayName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Pixel 8 Pro", "Pixel 8 Pro"},
		{"Café", "Café"},
		{"A\nB", "A B"},
		{"A\r\nB", "A  B"},
		{"A\tB", "A B"},
		{"\x1b[2JPhone", "Phone"},
		{"\x1b[31mRed\x1b[0m", "Red"},
		{"\x1b]0;title\x07Phone", "Phone"},
	}
	for _, tc := range cases {
		if got := DisplayName(tc.in); got != tc.want {
			t.Errorf("DisplayName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIdentityTargetProtocolVersionAcceptsAndroidString(t *testing.T) {
	for _, raw := range []string{`{"targetProtocolVersion":"8"}`, `{"targetProtocolVersion":8}`} {
		var body IdentityBody
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			t.Fatalf("decode identity %s: %v", raw, err)
		}
		if body.TargetProtocolVersion != 8 {
			t.Errorf("target protocol version = %d, want 8", body.TargetProtocolVersion)
		}
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		var wire map[string]any
		if err := json.Unmarshal(encoded, &wire); err != nil {
			t.Fatal(err)
		}
		if _, ok := wire["targetProtocolVersion"].(float64); !ok {
			t.Fatalf("targetProtocolVersion must marshal as a JSON number: %s", encoded)
		}
	}
}

func TestIdentityCertificateRoundTrip(t *testing.T) {
	pkt, err := NewIdentityPacketWithCertificate("device123", "name", "desktop", 0, nil, nil, "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n")
	if err != nil {
		t.Fatalf("NewIdentityPacketWithCertificate: %v", err)
	}
	var body IdentityBody
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Certificate == "" {
		t.Fatal("certificate missing from identity body")
	}
	if body.TCPPort != 0 {
		t.Fatalf("tcpPort = %d, want 0", body.TCPPort)
	}
}

func TestValidDeviceID(t *testing.T) {
	valid := []string{
		"740bd4b9b4184ee497d6caf1da8151be",
		"a1b2c3d4_e5f6_4789_8abc_def012345678",
		"0123456789abcdef0123456789abcdef0123",
	}
	invalid := []string{"", "short", "x/../../../tmp/evil", strings.Repeat("a", 39), strings.Repeat("a", 32) + ".", strings.Repeat("é", 32)}
	for _, id := range valid {
		if !ValidDeviceID(id) {
			t.Errorf("ValidDeviceID(%q) = false", id)
		}
	}
	for _, id := range invalid {
		if ValidDeviceID(id) {
			t.Errorf("ValidDeviceID(%q) = true", id)
		}
	}
}
