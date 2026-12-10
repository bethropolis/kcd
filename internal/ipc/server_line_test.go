package ipc

import (
	"bufio"
	"errors"
	"strings"
	"testing"
)

func TestReadIPCLineRejectsOversizedRequest(t *testing.T) {
	reader := bufio.NewReaderSize(strings.NewReader(strings.Repeat("x", maxIPCLine+1)+"\n"), 4096)
	if _, err := readIPCLine(reader); !errors.Is(err, errIPCLineTooLong) {
		t.Fatalf("readIPCLine oversized error = %v, want %v", err, errIPCLineTooLong)
	}
}
