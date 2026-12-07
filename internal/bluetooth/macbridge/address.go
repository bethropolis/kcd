package macbridge

import (
	"fmt"
	"strings"
)

// Format selects the separator used in a macOS Bluetooth address string.
type Format int

const (
	// FormatColon renders a 48-bit address as AA:BB:CC:DD:EE:FF.
	FormatColon Format = iota
	// FormatHyphen renders a 48-bit address as aa-bb-cc-dd-ee-ff.
	FormatHyphen
)

// CanonicalToDarwin converts the shared canonical address into a macOS address
// string. Only a six-byte colon or hyphen address is accepted.
func CanonicalToDarwin(canonical string, format Format) (string, error) {
	hw, err := parseSixByteAddress(canonical)
	if err != nil {
		return "", err
	}
	if format == FormatHyphen {
		return formatAddress(hw, '-', "0123456789abcdef"), nil
	}
	return formatAddress(hw, ':', "0123456789ABCDEF"), nil
}

// DarwinToCanonical normalizes an address returned by macOS to uppercase colon
// form. Either separator is accepted, but mixed separators and non-48-bit
// values are rejected.
func DarwinToCanonical(value string) (string, error) {
	hw, err := parseSixByteAddress(value)
	if err != nil {
		return "", err
	}
	return formatAddress(hw, ':', "0123456789ABCDEF"), nil
}

func parseSixByteAddress(value string) ([6]byte, error) {
	var out [6]byte
	value = strings.TrimSpace(value)
	if len(value) != 17 {
		return out, fmt.Errorf("macbridge: invalid Bluetooth address %q", value)
	}
	separator := value[2]
	if separator != ':' && separator != '-' {
		return out, fmt.Errorf("macbridge: invalid Bluetooth address %q", value)
	}
	for i := 0; i < 6; i++ {
		offset := i * 3
		if i > 0 && value[offset-1] != separator {
			return out, fmt.Errorf("macbridge: invalid Bluetooth address %q", value)
		}
		high, ok := hexNibble(value[offset])
		if !ok {
			return out, fmt.Errorf("macbridge: invalid Bluetooth address %q", value)
		}
		low, ok := hexNibble(value[offset+1])
		if !ok {
			return out, fmt.Errorf("macbridge: invalid Bluetooth address %q", value)
		}
		out[i] = high<<4 | low
	}
	return out, nil
}

func hexNibble(value byte) (byte, bool) {
	switch {
	case value >= '0' && value <= '9':
		return value - '0', true
	case value >= 'a' && value <= 'f':
		return value - 'a' + 10, true
	case value >= 'A' && value <= 'F':
		return value - 'A' + 10, true
	default:
		return 0, false
	}
}

func formatAddress(hw [6]byte, separator byte, digits string) string {
	buf := make([]byte, 17)
	for i, b := range hw {
		offset := i * 3
		buf[offset] = digits[b>>4]
		buf[offset+1] = digits[b&0x0f]
		if i < 5 {
			buf[offset+2] = separator
		}
	}
	return string(buf)
}
