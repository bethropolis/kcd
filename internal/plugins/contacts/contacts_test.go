package contacts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/testutil"
)

func testPlugin(t *testing.T) *ContactsPlugin {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	return NewContactsPlugin(nil, log.NewTest(t))
}

func TestParseVCard(t *testing.T) {
	vcard := "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Ada Lovelace\r\nTEL;TYPE=CELL:+1-555-0100\r\nTEL;TYPE=HOME:+1-555-0101\r\nEMAIL:ada@example.com\r\nREV:973486597\r\nEND:VCARD"
	name, phones, emails := parseVCard(vcard)
	if name != "Ada Lovelace" {
		t.Errorf("name = %q", name)
	}
	if len(phones) != 2 || phones[0] != "+1-555-0100" {
		t.Errorf("phones = %v", phones)
	}
	if len(emails) != 1 || emails[0] != "ada@example.com" {
		t.Errorf("emails = %v", emails)
	}
}

func TestParseVCardFoldingAndControls(t *testing.T) {
	// Folded FN line + control char + overlong value.
	vcard := "BEGIN:VCARD\nFN:John\x00 Smi\n th\nTEL:123\nEND:VCARD"
	name, phones, _ := parseVCard(vcard)
	if name != "John Smith" {
		t.Errorf("folded/controls name = %q", name)
	}
	if len(phones) != 1 {
		t.Errorf("phones = %v", phones)
	}

	long := "FN:" + strings.Repeat("x", 500)
	name, _, _ = parseVCard("BEGIN:VCARD\n" + long + "\nEND:VCARD")
	if len(name) != maxDisplayLen {
		t.Errorf("name not truncated: len=%d", len(name))
	}
}

func TestCoerceTimestamp(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want int64
	}{
		{"string", `"973486597"`, 973486597},
		{"string spaces", `"  42 "`, 42},
		{"int", `973486597`, 973486597},
		{"garbage string", `"soon"`, 0},
		{"bool", `true`, 0},
		{"null", `null`, 0},
		{"negative float", `-5`, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := coerceTimestamp(json.RawMessage(tc.raw)); got != tc.want {
				t.Errorf("coerceTimestamp(%s) = %d, want %d", tc.raw, got, tc.want)
			}
		})
	}
}

func TestSanitizeUID(t *testing.T) {
	if got := sanitizeUID("1234iabc"); got != "1234iabc" {
		t.Errorf("plain uid mangled: %q", got)
	}
	if got := sanitizeUID("../../etc"); strings.ContainsAny(got, "/\\") {
		t.Errorf("traversal not neutralized: %q", got)
	}
	if sanitizeUID("") != "" {
		t.Error("empty uid must stay empty (caller rejects)")
	}
}

func TestContactPathConfined(t *testing.T) {
	dir := t.TempDir()
	if _, err := contactPath(dir, "../evil"); err == nil {
		// sanitized to plain underscores — must still resolve inside dir
		t.Log("traversal neutralized by sanitizer")
	}
	p, err := contactPath(dir, "abc123")
	if err != nil {
		t.Fatalf("valid uid rejected: %v", err)
	}
	if filepath.Dir(p) != dir {
		t.Errorf("path escapes dir: %q", p)
	}
	if _, err := contactPath(dir, ""); err == nil {
		t.Error("empty uid must be rejected")
	}
}

func TestChunkUIDs(t *testing.T) {
	var uids []string
	for i := 0; i < 250; i++ {
		uids = append(uids, string(rune('a'+i%26))+strings.Repeat("x", i%5))
	}
	chunks := chunkUIDs(uids, vcardChunkSize)
	if len(chunks) != 3 {
		t.Fatalf("expected 3 chunks, got %d", len(chunks))
	}
	for _, c := range chunks {
		if len(c) > vcardChunkSize {
			t.Errorf("chunk exceeds size: %d", len(c))
		}
	}
	if len(chunkUIDs(nil, vcardChunkSize)) != 0 {
		t.Error("nil must yield no chunks")
	}
}

// Full round trip: uids response -> vcard request emitted -> vcards
// response -> files + index + List output.
func TestSyncRoundTrip(t *testing.T) {
	p := testPlugin(t)
	dev := testutil.NewFakeSender("dev1")

	uidsBody, _ := json.Marshal(map[string]any{
		"uids": []string{"u1", "u2"},
		"u1":   "100",
		"u2":   200,
	})
	p.handleUIDsResponse(dev, uidsBody)

	if len(dev.Sent()) != 1 {
		t.Fatalf("expected 1 vcard request, got %d", len(dev.Sent()))
	}
	if dev.Sent()[0].Type != PacketTypeContactsRequestVCards {
		t.Errorf("wrong request type: %s", dev.Sent()[0].Type)
	}

	vcardsBody, _ := json.Marshal(map[string]any{
		"uids": []string{"u1", "u2"},
		"u1":   "BEGIN:VCARD\nFN:Alice\nTEL:111\nEND:VCARD",
		"u2":   "BEGIN:VCARD\nFN:Bob\nEMAIL:bob@x.y\nEND:VCARD",
	})
	p.handleVCardsResponse("dev1", vcardsBody)

	list := p.List("dev1")
	if len(list) != 2 {
		t.Fatalf("expected 2 contacts, got %d", len(list))
	}
	if list[0].Name != "Alice" || list[1].Name != "Bob" {
		t.Errorf("bad sort/content: %+v", list)
	}
	if len(list[0].Phones) != 1 || list[0].Phones[0] != "111" {
		t.Errorf("phones wrong: %+v", list[0])
	}
	if list[0].Timestamp != 100 || list[1].Timestamp != 200 {
		t.Errorf("timestamps wrong: %+v", list)
	}

	for _, uid := range []string{"u1", "u2"} {
		path, err := contactPath(filepath.Join(p.baseDir, "dev1"), uid)
		if err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatalf("missing vcf for %s: %v", uid, err)
		}
		if fi.Mode().Perm() != 0600 {
			t.Errorf("vcf perms = %o, want 600", fi.Mode().Perm())
		}
	}
}

// Second sync with changed timestamp refetches; unchanged contacts don't.
func TestSyncDiff(t *testing.T) {
	p := testPlugin(t)
	dev := testutil.NewFakeSender("dev1")

	first, _ := json.Marshal(map[string]any{"uids": []string{"u1"}, "u1": "100"})
	p.handleUIDsResponse(dev, first)
	if len(dev.Sent()) != 1 {
		t.Fatalf("first sync must request vcard, sent=%d", len(dev.Sent()))
	}
	vcards, _ := json.Marshal(map[string]any{
		"uids": []string{"u1"},
		"u1":   "BEGIN:VCARD\nFN:Alice\nEND:VCARD",
	})
	p.handleVCardsResponse("dev1", vcards)

	dev.ResetSent()
	same, _ := json.Marshal(map[string]any{"uids": []string{"u1"}, "u1": "100"})
	p.handleUIDsResponse(dev, same)
	if len(dev.Sent()) != 0 {
		t.Error("unchanged contact must not be refetched")
	}

	dev.ResetSent()
	changed, _ := json.Marshal(map[string]any{"uids": []string{"u1"}, "u1": "101"})
	p.handleUIDsResponse(dev, changed)
	if len(dev.Sent()) != 1 {
		t.Error("changed timestamp must trigger refetch")
	}
}

// A skipped/failed vCard fetch leaves Fetched=false with the timestamp
// already recorded; the next sync must retry even though the stamp matches.
func TestSyncRefetchesUnfetchedAfterSkippedVCard(t *testing.T) {
	p := testPlugin(t)
	dev := testutil.NewFakeSender("dev1")

	uidsBody, _ := json.Marshal(map[string]any{"uids": []string{"u1"}, "u1": "100"})
	p.handleUIDsResponse(dev, uidsBody)
	if len(dev.Sent()) != 1 {
		t.Fatalf("first sync must request vcard, sent=%d", len(dev.Sent()))
	}

	// Phone replies without the vCard body for u1: skipped, never fetched.
	skippedBody, _ := json.Marshal(map[string]any{"uids": []string{"u1"}})
	p.handleVCardsResponse("dev1", skippedBody)
	if list := p.List("dev1"); len(list) != 0 {
		t.Fatalf("unfetched contact listed: %+v", list)
	}

	dev.ResetSent()
	p.handleUIDsResponse(dev, uidsBody)
	if len(dev.Sent()) != 1 {
		t.Errorf("unfetched contact must be refetched on next sync, sent=%d", len(dev.Sent()))
	}
}

// Stale entries are deleted on non-empty responses, never on empty ones.
func TestSyncDeleteGuard(t *testing.T) {
	p := testPlugin(t)
	dev := testutil.NewFakeSender("dev1")

	seed, _ := json.Marshal(map[string]any{"uids": []string{"u1"}, "u1": "1"})
	p.handleUIDsResponse(dev, seed)
	vcards, _ := json.Marshal(map[string]any{
		"uids": []string{"u1"},
		"u1":   "BEGIN:VCARD\nFN:Gone\nEND:VCARD",
	})
	p.handleVCardsResponse("dev1", vcards)
	if len(p.List("dev1")) != 1 {
		t.Fatal("seed failed")
	}

	empty, _ := json.Marshal(map[string]any{"uids": []string{}})
	p.handleUIDsResponse(dev, empty)
	if len(p.List("dev1")) != 1 {
		t.Error("empty uids response must not delete cache")
	}

	without, _ := json.Marshal(map[string]any{"uids": []string{"u2"}, "u2": "2"})
	p.handleUIDsResponse(dev, without)
	for _, ct := range p.List("dev1") {
		if ct.UID == "u1" {
			t.Error("stale contact must be deleted on non-empty response")
		}
	}
}

func TestForgetDevice(t *testing.T) {
	p := testPlugin(t)
	dev := testutil.NewFakeSender("dev1")

	seed, _ := json.Marshal(map[string]any{"uids": []string{"u1"}, "u1": "1"})
	p.handleUIDsResponse(dev, seed)
	vcards, _ := json.Marshal(map[string]any{
		"uids": []string{"u1"},
		"u1":   "BEGIN:VCARD\nFN:Gone\nEND:VCARD",
	})
	p.handleVCardsResponse("dev1", vcards)
	if len(p.List("dev1")) != 1 {
		t.Fatal("seed failed")
	}

	if err := p.ForgetDevice("dev1"); err != nil {
		t.Fatalf("ForgetDevice failed: %v", err)
	}
	if len(p.List("dev1")) != 0 {
		t.Error("cache must be empty after forget")
	}
	if _, err := os.Stat(filepath.Join(p.baseDir, "dev1")); !os.IsNotExist(err) {
		t.Error("device dir must be removed")
	}
}

func TestListEmptyWhenNeverSynced(t *testing.T) {
	p := testPlugin(t)
	if list := p.List("ghost"); len(list) != 0 {
		t.Errorf("never-synced device must list empty, got %v", list)
	}
}

// Issue #38: vCard 2.1 FN with ENCODING=QUOTED-PRINTABLE must be decoded,
// not stored with =XX escapes intact.
func TestParseVCardQuotedPrintable(t *testing.T) {
	vcard := "BEGIN:VCARD\nVERSION:2.1\nFN;CHARSET=UTF-8;ENCODING=QUOTED-PRINTABLE:=44=61=76=C3=AD=64=20=49=72=65=6C=61=6E=64\nTEL:+1-555-0100\nEND:VCARD"
	name, _, _ := parseVCard(vcard)
	if name != "Davíd Ireland" {
		t.Errorf("qp name = %q, want %q", name, "Davíd Ireland")
	}

	// Emoji name + folded QP soft break (`=` EOL + space continuation).
	vcard = "BEGIN:VCARD\nVERSION:2.1\nFN;CHARSET=UTF-8;ENCODING=QUOTED-PRINTABLE:=50=61=74=20=F0=9F=92=A\n A\nTEL:1\nEND:VCARD"
	name, _, _ = parseVCard(vcard)
	if name != "Pat 💪" {
		t.Errorf("folded qp name = %q, want %q", name, "Pat 💪")
	}

	// Malformed QP must keep the raw value, not drop the contact.
	vcard = "BEGIN:VCARD\nFN;ENCODING=QUOTED-PRINTABLE:=ZZ=not-hex\nEND:VCARD"
	name, _, _ = parseVCard(vcard)
	if name != "=ZZ=not-hex" {
		t.Errorf("malformed qp name = %q, want raw passthrough", name)
	}

	// Plain FN containing `=` must not be touched (no ENCODING param).
	vcard = "BEGIN:VCARD\nFN:a=b\nEND:VCARD"
	name, _, _ = parseVCard(vcard)
	if name != "a=b" {
		t.Errorf("plain name = %q, want %q", name, "a=b")
	}
}

func TestCleanDisplayValueTruncatesAtUTF8Boundary(t *testing.T) {
	got := cleanDisplayValue(strings.Repeat("😀", 100))
	if len(got) > maxDisplayLen {
		t.Fatalf("display value length %d exceeds cap %d", len(got), maxDisplayLen)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("display value truncated mid-rune: %q", got)
	}
}

func TestTruncateDisplayUTF8KeepsRuneBoundary(t *testing.T) {
	if got := truncateDisplayUTF8("a🙂b", 4); got != "a" {
		t.Fatalf("truncateDisplayUTF8 = %q, want a", got)
	}
	if got := truncateDisplayUTF8("a🙂b", 5); got != "a🙂" {
		t.Fatalf("truncateDisplayUTF8 = %q, want a🙂", got)
	}
}

func TestSaveIndexRoundTripLeavesNoTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	idx := map[string]indexEntry{
		"uid-1": {Name: "Ada", Phones: []string{"123"}, Fetched: true},
	}
	if err := saveIndex(dir, idx); err != nil {
		t.Fatal(err)
	}
	loaded := loadIndex(dir)
	if got := loaded["uid-1"].Name; got != "Ada" {
		t.Fatalf("loaded name = %q, want Ada", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".index-") {
			t.Fatalf("temporary index file left behind: %s", entry.Name())
		}
	}
}

func TestForgetGenerationBumpsOnForget(t *testing.T) {
	p := &ContactsPlugin{baseDir: t.TempDir()}
	gen := p.forgetGeneration("dev1")
	if p.forgottenSince("dev1", gen) {
		t.Fatal("forgottenSince true before any forget")
	}
	if err := p.ForgetDevice("dev1"); err != nil {
		t.Fatal(err)
	}
	if !p.forgottenSince("dev1", gen) {
		t.Fatal("forgottenSince false after ForgetDevice")
	}
}
