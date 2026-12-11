package mpris

import "github.com/godbus/dbus/v5"

// D-Bus values come from arbitrary local media players, not just
// spec-perfect ones: Volume may arrive as int32, Position as uint64, a
// metadata field may be nil. Every extraction below is comma-ok so a
// misbehaving player degrades the affected field instead of panicking
// the daemon from an unrecovered watcher goroutine.

func variantString(props map[string]dbus.Variant, key string) (string, bool) {
	v, ok := props[key]
	if !ok {
		return "", false
	}
	s, ok := v.Value().(string)
	return s, ok
}

func variantBool(props map[string]dbus.Variant, key string) (bool, bool) {
	v, ok := props[key]
	if !ok {
		return false, false
	}
	b, ok := v.Value().(bool)
	return b, ok
}

func variantFloat(props map[string]dbus.Variant, key string) (float64, bool) {
	v, ok := props[key]
	if !ok {
		return 0, false
	}
	return variantFloatValue(v)
}

func variantInt(props map[string]dbus.Variant, key string) (int64, bool) {
	v, ok := props[key]
	if !ok {
		return 0, false
	}
	return variantIntValue(v)
}

func variantFloatValue(v dbus.Variant) (float64, bool) {
	switch n := v.Value().(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	case int32:
		return float64(n), true
	case uint32:
		return float64(n), true
	case int:
		return float64(n), true
	default:
		return 0, false
	}
}

func variantIntValue(v dbus.Variant) (int64, bool) {
	switch n := v.Value().(type) {
	case int64:
		return n, true
	case uint64:
		if n > 1<<63-1 {
			return 0, false
		}
		return int64(n), true
	case int32:
		return int64(n), true
	case uint32:
		return int64(n), true
	case int:
		return int64(n), true
	case float64:
		return int64(n), true
	case float32:
		return int64(n), true
	default:
		return 0, false
	}
}
