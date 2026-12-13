package daemon

import (
	"crypto/tls"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
)

func TestProtocolCompatMatrixCoversAllCapabilities(t *testing.T) {
	docPath := filepath.Join("..", "..", "docs", "PROTOCOL_COMPAT.md")
	data, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("read PROTOCOL_COMPAT.md: %v", err)
	}
	content := string(data)

	cfg := config.Defaults()
	// Plugins with background D-Bus watchers outlive this capability check, so
	// a test logger would log after the test completes under -race.
	logger := log.Nop()
	bus := events.NewBus(logger)
	reg := plugin.NewRegistry(logger)
	devices := device.NewRegistry(bus)

	setupPlugins(cfg, bus, &tls.Config{}, logger, devices, nil, func() {}, reg)
	incoming, outgoing := reg.Capabilities()

	for _, pktType := range append(incoming, outgoing...) {
		if !strings.Contains(content, pktType) {
			t.Errorf("capability %q missing from PROTOCOL_COMPAT.md", pktType)
		}
	}

	// Reverse direction: every matrix row claiming a direction must match
	// the advertised capabilities, so the doc cannot invent packet types
	// or directions no plugin implements. Identity is core transport,
	// not a plugin capability, so it is exempt.
	inSet := make(map[string]bool, len(incoming))
	for _, t := range incoming {
		inSet[t] = true
	}
	outSet := make(map[string]bool, len(outgoing))
	for _, t := range outgoing {
		outSet[t] = true
	}
	for _, line := range strings.Split(content, "\n") {
		if !strings.HasPrefix(line, "| `kdeconnect.") {
			continue
		}
		fields := strings.Split(line, "|")
		if len(fields) < 5 {
			continue
		}
		pktType := strings.Trim(fields[1], " `")
		if pktType == "kdeconnect.identity" {
			continue
		}
		// Digitizer is not registered on macOS (setupPlugins skips it:
		// uinput tablets are Linux-only), so its matrix rows legitimately
		// have no advertised capabilities there.
		if runtime.GOOS == "darwin" && (pktType == "kdeconnect.digitizer" || pktType == "kdeconnect.digitizer.session") {
			continue
		}
		if strings.Contains(fields[2], "✓") && !inSet[pktType] {
			t.Errorf("matrix claims inbound %q but no plugin advertises it incoming", pktType)
		}
		if strings.Contains(fields[3], "✓") && !outSet[pktType] {
			t.Errorf("matrix claims outbound %q but no plugin advertises it outgoing", pktType)
		}
		// And the converse: advertised directions must be claimed.
		if inSet[pktType] && !strings.Contains(fields[2], "✓") {
			t.Errorf("plugin advertises inbound %q but matrix does not claim it", pktType)
		}
		if outSet[pktType] && !strings.Contains(fields[3], "✓") {
			t.Errorf("plugin advertises outbound %q but matrix does not claim it", pktType)
		}
	}
}
