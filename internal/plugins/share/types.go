package share

import (
	"context"
	"crypto/tls"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/transport"
)

type progressThrottle struct {
	bus      *events.Bus
	deviceID string
	filename string
	total    int64
	interval time.Duration
	mu       sync.Mutex
	last     time.Time
	pending  int64
}

func newProgressThrottle(bus *events.Bus, deviceID, filename string, total int64) *progressThrottle {
	return &progressThrottle{
		bus:      bus,
		deviceID: deviceID,
		filename: filename,
		total:    total,
		interval: 500 * time.Millisecond,
	}
}

func (t *progressThrottle) Update(current, _ int64) {
	if t.bus == nil {
		return
	}
	t.mu.Lock()
	t.pending = current
	now := time.Now()
	if now.Sub(t.last) < t.interval {
		t.mu.Unlock()
		return
	}
	t.last = now
	cur := t.pending
	t.mu.Unlock()

	t.bus.Publish(events.TypeShareProgress, t.deviceID, map[string]any{
		"file":    t.filename,
		"current": cur,
		"total":   t.total,
	})
}

const (
	// maxConcurrentShareReceives bounds simultaneous inbound transfers:
	// each holds a goroutine, a temp file, and a side-channel connection.
	maxConcurrentShareReceives = 2
	// shareReceiveTimeout is the absolute bound on one receive, complementing
	// the side-channel idle timeout: a peer trickling bytes forever must
	// not hold its goroutine and destination file indefinitely.
	shareReceiveTimeout = 30 * time.Minute
)

type SharePlugin struct {
	sidechannel transport.SidechannelOptions
	DownloadDir string
	cfg         config.ShareConfig
	TLSConfig   *tls.Config
	Logger      log.Logger
	bus         *events.Bus

	mu             sync.Mutex
	receiveSem     chan struct{}
	receiveCancels map[string]map[uint64]context.CancelFunc
	receiveSeq     uint64
}

// ShareBody carries the metadata for kdeconnect.share.request packets
// (file transfers, raw text snippets, and openable URLs).
type ShareBody struct {
	Filename         string `json:"filename,omitempty"`
	NumberOfFiles    int    `json:"numberOfFiles,omitempty"`
	TotalPayloadSize int64  `json:"totalPayloadSize,omitempty"`
	LastModified     int64  `json:"lastModified,omitempty"`
	CreationTime     int64  `json:"creationTime,omitempty"`
	Text             string `json:"text,omitempty"`
	Url              string `json:"url,omitempty"`
	Open             bool   `json:"open,omitempty"`
}
