package ipc

import "fmt"

func validateSocketPath(path string) error {
	if len(path) > maxUnixSocketPath {
		return fmt.Errorf("ipc: socket path is %d bytes; maximum is %d bytes: %s", len(path), maxUnixSocketPath, path)
	}
	return nil
}
