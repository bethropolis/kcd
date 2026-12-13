package macbridge

import "testing"

func TestCanonicalToDarwin(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		format    Format
		want      string
		wantError bool
	}{
		{name: "uppercase colon", input: "AA:BB:CC:DD:EE:FF", format: FormatColon, want: "AA:BB:CC:DD:EE:FF"},
		{name: "lowercase colon", input: "aa:bb:cc:dd:ee:ff", format: FormatColon, want: "AA:BB:CC:DD:EE:FF"},
		{name: "hyphen to colon", input: "aa-bb-cc-dd-ee-ff", format: FormatColon, want: "AA:BB:CC:DD:EE:FF"},
		{name: "colon to hyphen", input: "AA:BB:CC:DD:EE:FF", format: FormatHyphen, want: "aa-bb-cc-dd-ee-ff"},
		{name: "trim edges", input: "  AA:BB:CC:DD:EE:FF	", format: FormatColon, want: "AA:BB:CC:DD:EE:FF"},
		{name: "mixed separators", input: "AA:BB-CC:DD:EE:FF", format: FormatColon, wantError: true},
		{name: "internal space", input: "AA:BB:CC:DD:EE: F", format: FormatColon, wantError: true},
		{name: "EUI-64", input: "AA:BB:CC:DD:EE:FF:00:11", format: FormatColon, wantError: true},
		{name: "short", input: "AA:BB:CC:DD:EE", format: FormatColon, wantError: true},
		{name: "dotted", input: "aabb.ccdd.eeff", format: FormatColon, wantError: true},
		{name: "non hex", input: "GG:BB:CC:DD:EE:FF", format: FormatColon, wantError: true},
		{name: "empty", input: "", format: FormatColon, wantError: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CanonicalToDarwin(tt.input, tt.format)
			if tt.wantError {
				if err == nil {
					t.Fatalf("CanonicalToDarwin(%q) = %q, want error", tt.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("CanonicalToDarwin(%q): %v", tt.input, err)
			}
			if got != tt.want {
				t.Fatalf("CanonicalToDarwin(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestDarwinToCanonical(t *testing.T) {
	tests := []struct {
		input     string
		want      string
		wantError bool
	}{
		{input: "AA:BB:CC:DD:EE:FF", want: "AA:BB:CC:DD:EE:FF"},
		{input: "aa:bb:cc:dd:ee:ff", want: "AA:BB:CC:DD:EE:FF"},
		{input: "aa-bb-cc-dd-ee-ff", want: "AA:BB:CC:DD:EE:FF"},
		{input: " AA:BB:CC:DD:EE:FF ", want: "AA:BB:CC:DD:EE:FF"},
		{input: "AA:BB:CC:DD:EE:FF:00:11", wantError: true},
		{input: "AA:BB-CC:DD:EE:FF", wantError: true},
		{input: "aabb.ccdd.eeff", wantError: true},
		{input: "not-an-address", wantError: true},
	}
	for _, tt := range tests {
		got, err := DarwinToCanonical(tt.input)
		if tt.wantError {
			if err == nil {
				t.Fatalf("DarwinToCanonical(%q) = %q, want error", tt.input, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("DarwinToCanonical(%q): %v", tt.input, err)
		}
		if got != tt.want {
			t.Fatalf("DarwinToCanonical(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestAddressRoundTrip(t *testing.T) {
	const canonical = "01:23:45:67:89:AB"
	darwin, err := CanonicalToDarwin(canonical, FormatHyphen)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DarwinToCanonical(darwin)
	if err != nil {
		t.Fatal(err)
	}
	if got != canonical {
		t.Fatalf("round trip = %q, want %q", got, canonical)
	}
}
