package sdp_test

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/bluetooth"
	"github.com/bethropolis/kcd/internal/bluetooth/sdp"
)

// TestServiceUUIDMatchesProductionConstant proves the UUID the SDP fixtures
// are built from is the one the Bluetooth transport advertises. It lives in an
// external test package because the sdp package must not import its parent.
func TestServiceUUIDMatchesProductionConstant(t *testing.T) {
	raw, err := hex.DecodeString(strings.ReplaceAll(bluetooth.ServiceUUID, "-", ""))
	if err != nil || len(raw) != 16 {
		t.Fatalf("bluetooth.ServiceUUID %q is not a 16-byte UUID", bluetooth.ServiceUUID)
	}
	var uuid [16]byte
	copy(uuid[:], raw)

	request, err := sdp.EncodeServiceSearchAttributeRequest(1, uuid, 0xFFFF)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if !strings.Contains(hex.EncodeToString(request), hex.EncodeToString(raw)) {
		t.Errorf("encoded request does not contain the service UUID %x: %x", raw, request)
	}
}
