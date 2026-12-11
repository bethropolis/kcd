// Package cert handles TLS generation and fingerprinting. Identity is the
// cert's SHA256 fingerprint, and its CN must match the device ID.
package cert

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// GenerateSelfSigned creates a 2048-bit RSA key and 10-year self-signed cert;
// the deviceID becomes the CN, which peers verify against identity packets.
func GenerateSelfSigned(deviceID string) (*tls.Certificate, error) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("cert: generate RSA key: %w", err)
	}

	// KDE Connect uses -1 year to +10 years validity
	notBefore := time.Now().Add(-365 * 24 * time.Hour)
	notAfter := notBefore.Add(11 * 365 * 24 * time.Hour)

	serialNumberLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serialNumber, err := rand.Int(rand.Reader, serialNumberLimit)
	if err != nil {
		return nil, fmt.Errorf("cert: generate serial number: %w", err)
	}

	template := x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			CommonName:         deviceID,
			Organization:       []string{"KDE"},
			OrganizationalUnit: []string{"KDE Connect"},
		},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		IsCA:                  true, // KDE Connect requires self-signed certs to act as their own CA
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, &template, &template, &priv.PublicKey, priv)
	if err != nil {
		return nil, fmt.Errorf("cert: create certificate: %w", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)})

	tlsCert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("cert: load key pair: %w", err)
	}

	return &tlsCert, nil
}

// LoadOrGenerate loads a TLS certificate or generates and stores a new
// self-signed one (CN=deviceID) when neither file exists. A partial pair
// (exactly one file present) is fatal: silently regenerating would mint a
// new device fingerprint and break every phone-side pin without a trace.
func LoadOrGenerate(certFile, keyFile, deviceID string) (*tls.Certificate, error) {
	certExists, err := fileExists(certFile)
	if err != nil {
		return nil, err
	}
	keyExists, err := fileExists(keyFile)
	if err != nil {
		return nil, err
	}
	if certExists != keyExists {
		return nil, fmt.Errorf("cert: incomplete key pair: %s and %s must both exist (cert present: %v, key present: %v); restore the missing file, or remove both to regenerate (regeneration changes the device fingerprint and requires re-pairing)",
			certFile, keyFile, certExists, keyExists)
	}

	if certExists {
		tlsCert, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return nil, fmt.Errorf("cert: load existing %s: %w", certFile, err)
		}
		if err := validateLoadedCertificate(&tlsCert, deviceID); err != nil {
			return nil, err
		}
		return &tlsCert, nil
	}

	newCert, err := GenerateSelfSigned(deviceID)
	if err != nil {
		return nil, err
	}

	certBlock := &pem.Block{Type: "CERTIFICATE", Bytes: newCert.Certificate[0]}
	keyBytes, err := x509.MarshalPKCS8PrivateKey(newCert.PrivateKey)
	if err != nil {
		return nil, fmt.Errorf("cert: marshal private key: %w", err)
	}
	keyBlock := &pem.Block{Type: "PRIVATE KEY", Bytes: keyBytes}

	// Create the certificate's directory. filepath.Dir handles bare relative
	// names such as "cert.pem" without slicing past the string.
	certDir := filepath.Dir(certFile)
	if err := os.MkdirAll(certDir, 0700); err != nil {
		return nil, fmt.Errorf("cert: create dir: %w", err)
	}

	if err := writeFileAtomic(certFile, pem.EncodeToMemory(certBlock), 0600); err != nil {
		return nil, fmt.Errorf("cert: write cert file: %w", err)
	}
	if err := writeFileAtomic(keyFile, pem.EncodeToMemory(keyBlock), 0600); err != nil {
		return nil, fmt.Errorf("cert: write key file: %w", err)
	}

	return newCert, nil
}

func fileExists(path string) (bool, error) {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("cert: stat %s: %w", path, err)
	}
	return true, nil
}

// writeFileAtomic writes via temp file + sync + rename (plus directory
// fsync), mirroring the host-key pin store: a crash mid-write must not
// leave a truncated cert/key that fails every subsequent load.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".cert-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	dirFile, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer dirFile.Close()
	return dirFile.Sync()
}

func validateLoadedCertificate(cert *tls.Certificate, deviceID string) error {
	if len(cert.Certificate) == 0 {
		return fmt.Errorf("cert: loaded certificate is empty")
	}
	parsed, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return fmt.Errorf("cert: parse loaded certificate: %w", err)
	}
	if !MatchesDeviceID(parsed, deviceID) {
		return fmt.Errorf("cert: loaded certificate CN %q does not match device ID %q", parsed.Subject.CommonName, deviceID)
	}
	if time.Now().After(parsed.NotAfter) {
		return fmt.Errorf("cert: loaded certificate expired at %s", parsed.NotAfter.Format(time.RFC3339))
	}
	return nil
}

// ParsePEMCertificate decodes a single PEM certificate from an identity
// packet. Bluetooth identities carry the certificate instead of using TLS.
func ParsePEMCertificate(data string) (*x509.Certificate, error) {
	block, _ := pem.Decode([]byte(data))
	if block == nil {
		// Android and the KDE desktop both tolerate a bare base64 body in the
		// Bluetooth identity; some versions omit the PEM envelope.
		trimmed := strings.TrimSpace(data)
		if trimmed != "" && !strings.Contains(trimmed, "-----BEGIN") {
			block, _ = pem.Decode([]byte("-----BEGIN CERTIFICATE-----\n" + trimmed + "\n-----END CERTIFICATE-----\n"))
		}
	}
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, fmt.Errorf("cert: identity does not contain a PEM certificate")
	}
	parsed, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("cert: parse identity certificate: %w", err)
	}
	return parsed, nil
}

// Fingerprint returns the SHA256 hex string of the given certificate.
// This is used for verifying device identity after pairing.
func Fingerprint(cert *x509.Certificate) string {
	hash := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(hash[:])
}

// PinnedFingerprint returns the peer cert's hex fingerprint, or "" when
// unavailable: side-channel dials then fail closed (see VerifySideChannelPeer).
func PinnedFingerprint(peer *x509.Certificate) string {
	if peer == nil {
		return ""
	}
	return Fingerprint(peer)
}

// MatchesDeviceID compares certificate CNs after KDE Connect's identity normalization.
// Android may use hyphens in certificate CNs while identity packets use underscores.
func MatchesDeviceID(peer *x509.Certificate, deviceID string) bool {
	if peer == nil {
		return false
	}
	cn := peer.Subject.CommonName
	return cn == deviceID || strings.ReplaceAll(cn, "-", "_") == strings.ReplaceAll(deviceID, "-", "_")
}

// VerifySideChannelPeer checks the side-channel cert against the pinned
// fingerprint. An empty expected fingerprint fails closed: the CN alone is
// mintable by anyone with a self-signed cert, so skipping the pin check
// would authenticate nothing.
func VerifySideChannelPeer(state tls.ConnectionState, expectedFP string) error {
	if len(state.PeerCertificates) == 0 {
		return fmt.Errorf("cert: side-channel peer presented no certificate")
	}
	if expectedFP == "" {
		return fmt.Errorf("cert: side-channel peer fingerprint is required")
	}
	if actual := Fingerprint(state.PeerCertificates[0]); !strings.EqualFold(actual, expectedFP) {
		return fmt.Errorf("cert: side-channel peer fingerprint mismatch")
	}
	return nil
}

// VerificationKey generates the pairing code: DER keys larger-first plus the
// request timestamp (v8+ only). First 8 hex characters, uppercased.
func VerificationKey(localCert, remoteCert *x509.Certificate, timestampSec int64) string {
	var localKey, remoteKey []byte
	if localCert != nil && localCert.PublicKey != nil {
		localKey, _ = x509.MarshalPKIXPublicKey(localCert.PublicKey)
	}
	if remoteCert != nil && remoteCert.PublicKey != nil {
		remoteKey, _ = x509.MarshalPKIXPublicKey(remoteCert.PublicKey)
	}

	var combined []byte
	if bytes.Compare(localKey, remoteKey) < 0 {
		combined = append(remoteKey, localKey...)
	} else {
		combined = append(localKey, remoteKey...)
	}

	h := sha256.New()
	h.Write(combined)
	if timestampSec > 0 {
		h.Write([]byte(strconv.FormatInt(timestampSec, 10)))
	}
	sum := h.Sum(nil)
	return strings.ToUpper(hex.EncodeToString(sum[:4]))
}

// TLSConfig returns the standard tls.Config used for KDE Connect.
func TLSConfig(cert *tls.Certificate) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{*cert},
		// We use self-signed certs and custom fingerprint verification.
		InsecureSkipVerify: true,
		// Require clients to present their cert for verification against our stored pairing list.
		ClientAuth: tls.RequireAnyClientCert,
	}
}
