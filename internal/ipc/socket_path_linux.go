//go:build linux

package ipc

import "syscall"

const maxUnixSocketPath = len(syscall.RawSockaddrUnix{}.Path) - 1
