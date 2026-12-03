package transport

import (
	"context"

	"github.com/bethropolis/kcd/internal/protocol"
)

// PayloadSender streams a file over a prepared payload channel.
type PayloadSender interface {
	// TransferInfo is embedded in the packet so the peer can find the channel.
	TransferInfo() *protocol.TransferInfo
	// Send streams the file; onProgress may be nil.
	Send(ctx context.Context, onProgress func(sent, total int64)) error
	// Close releases the listener or channel. It must be safe to call twice.
	Close() error
}

// PayloadLink opens payload channels for the transport that owns it.
type PayloadLink interface {
	// PrepareSend reserves a channel and returns its transfer info. The caller
	// sends the packet, then calls Send. A failed send must call Close.
	PrepareSend(ctx context.Context, path string, size int64) (PayloadSender, error)
	// Receive accepts exactly size bytes and writes them atomically to dest.
	Receive(ctx context.Context, info *protocol.TransferInfo, size int64, dest string, opts ReceiveOptions) (int64, error)
}
