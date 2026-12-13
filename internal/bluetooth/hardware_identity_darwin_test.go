//go:build darwin

package bluetooth

import (
	"encoding/pem"
	"testing"

	"github.com/bethropolis/kcd/internal/cert"
	"github.com/bethropolis/kcd/internal/protocol"
)

const hardwareTestDeviceID = "0123456789abcdef0123456789abcdef"

// hardwareIdentity builds the identity a real Bluetooth peer must send. The
// Android server parses the certificate field and, on failure, abandons its
// accept loop until the app restarts, so a certificate-less identity poisons
// every later session.
func hardwareIdentity(t *testing.T, name string) *protocol.Packet {
	t.Helper()
	tlsCert, err := cert.GenerateSelfSigned(hardwareTestDeviceID)
	if err != nil {
		t.Fatalf("generate certificate: %v", err)
	}
	pemCert := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsCert.Certificate[0]}))
	pkt, err := protocol.NewIdentityPacketWithCertificate(
		hardwareTestDeviceID, name, "desktop", 0, nil, nil, pemCert)
	if err != nil {
		t.Fatalf("build identity: %v", err)
	}
	return pkt
}
