package daemon

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/config"
)

func TestConfigAPIWritableBluetoothEnabled(t *testing.T) {
	values, err := configAPIWritableValues(map[string]json.RawMessage{
		"bluetooth.enabled": json.RawMessage("true"),
	})
	if err != nil {
		t.Fatal(err)
	}
	section, ok := values["bluetooth"].(map[string]any)
	if !ok {
		t.Fatalf("values = %#v, want a bluetooth section", values)
	}
	if enabled, ok := section["enabled"].(bool); !ok || !enabled {
		t.Fatalf("bluetooth.enabled = %#v, want true", section["enabled"])
	}
}

func TestConfigAPIRejectsNonBooleanBluetoothEnabled(t *testing.T) {
	_, err := configAPIWritableValues(map[string]json.RawMessage{
		"bluetooth.enabled": json.RawMessage(`"yes"`),
	})
	if err == nil || !strings.Contains(err.Error(), "requires a boolean") {
		t.Fatalf("error = %v, want a boolean type error", err)
	}
}

func TestConfigAPIAdvertisesBluetoothEnabled(t *testing.T) {
	var found bool
	for _, entry := range configAPISchema() {
		if entry["key"] == "bluetooth.enabled" {
			found = true
			if entry["type"] != "bool" {
				t.Fatalf("schema entry = %#v, want bool", entry)
			}
		}
	}
	if !found {
		t.Fatal("config schema does not advertise bluetooth.enabled")
	}
	values := configAPIValues(config.Defaults())
	if _, ok := values["bluetooth.enabled"]; !ok {
		t.Fatal("config get does not expose bluetooth.enabled")
	}
}
