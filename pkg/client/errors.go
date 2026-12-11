package client

import "errors"

var (
	ErrInvalidPayload          = errors.New("invalid payload")
	ErrDeviceNotFound          = errors.New("device not found")
	ErrPluginDisabled          = errors.New("plugin disabled")
	ErrPluginDisabledForDevice = errors.New("plugin disabled for device")
	ErrTimeout                 = errors.New("timeout")
	ErrNotSupported            = errors.New("not supported")
	ErrPermissionDenied        = errors.New("permission denied")
	ErrInternal                = errors.New("internal error")
)

// Error is a stable daemon error returned by an IPC request.
type Error struct {
	Code    string
	Message string
	Details []byte
}

func (e *Error) Error() string { return e.Message }

func (e *Error) Is(target error) bool {
	switch e.Code {
	case "invalid_payload":
		return target == ErrInvalidPayload
	case "device_not_found":
		return target == ErrDeviceNotFound
	case "plugin_disabled":
		return target == ErrPluginDisabled
	case "plugin_disabled_for_device":
		return target == ErrPluginDisabledForDevice
	case "timeout":
		return target == ErrTimeout
	case "not_supported":
		return target == ErrNotSupported
	case "permission_denied":
		return target == ErrPermissionDenied
	case "internal":
		return target == ErrInternal
	}
	return false
}
