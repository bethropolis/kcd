package mousepad

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/macinput"
	"github.com/bethropolis/kcd/internal/protocol"
)

func (p *MousepadPlugin) Handle(_ context.Context, _ device.Peer, pkt *protocol.Packet) error {
	var body MousepadBody
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		return fmt.Errorf("mousepad: decode body: %w", err)
	}
	if p.useCliclick || p.useNative {
		if len(body.Key) > maxCliclickTextBytes || strings.IndexByte(body.Key, 0) >= 0 {
			return fmt.Errorf("mousepad: reject invalid macOS text input")
		}
		if !validCliclickDelta(body.Dx) || !validCliclickDelta(body.Dy) {
			return fmt.Errorf("mousepad: reject invalid macOS pointer delta")
		}
	}

	isPointerMove := (body.Dx != 0 || body.Dy != 0) && !body.Scroll && !body.SingleClick && !body.DoubleClick &&
		!body.RightClick && !body.MiddleClick && !body.SingleHold && !body.SingleRel &&
		body.Key == "" && body.SpecialKey == 0

	p.queueMu.Lock()
	if isPointerMove {
		p.moveX += body.Dx
		p.moveY += body.Dy
	} else {
		p.queue = append(p.queue, body)
	}
	p.queueMu.Unlock()

	select {
	case p.queueWake <- struct{}{}:
	default:
	}
	return nil
}

const maxCliclickTextBytes = 4096

func validCliclickDelta(value float64) bool {
	// Oversized pointer deltas can wrap when the shared motion coalescer converts
	// them to int32 and could move the cursor unpredictably.
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= -1_000_000 && value <= 1_000_000
}

const minMoveInterval = 8 * time.Millisecond

func (p *MousepadPlugin) moveInterval() time.Duration {
	if p.useCliclick {
		// Cliclick exits after each command, so combine touchpad deltas into
		// fewer invocations instead of launching a process for every packet.
		// A 16 ms window keeps the pointer near 60 updates per second without
		// making the command-per-update process cost the packet rate.
		return 16 * time.Millisecond
	}
	return minMoveInterval
}

// worker is the single persistent goroutine that processes all mousepad events.
func (p *MousepadPlugin) worker() {
	var (
		moveTimer     *time.Timer
		moveTimerCh   <-chan time.Time
		lastMoveFlush time.Time
	)
	defer func() {
		if moveTimer != nil {
			moveTimer.Stop()
		}
	}()

	flushMove := func() {
		p.queueMu.Lock()
		stepX := int32(p.moveX)
		stepY := int32(p.moveY)
		var (
			moveBody MousepadBody
			hasMove  bool
		)
		if stepX != 0 || stepY != 0 {
			hasMove = true
			moveBody = MousepadBody{
				Dx: float64(stepX),
				Dy: float64(stepY),
			}
			p.moveX -= float64(stepX)
			p.moveY -= float64(stepY)
		}
		p.queueMu.Unlock()

		if hasMove {
			lastMoveFlush = time.Now()
			p.handleMove(moveBody)
		}
	}

	for {
		select {
		case <-p.ctx.Done():
			return

		case <-moveTimerCh:
			moveTimerCh = nil
			flushMove()

		case <-p.queueWake:
			for {
				p.queueMu.Lock()
				hasEvent := len(p.queue) > 0
				var eventBody MousepadBody
				if hasEvent {
					eventBody = p.queue[0]
					p.queue = p.queue[1:]
				}
				stepX := int32(p.moveX)
				stepY := int32(p.moveY)
				hasPendingMove := stepX != 0 || stepY != 0
				p.queueMu.Unlock()

				// If there's an event (click, key, etc.), flush pending move first to preserve ordering
				if hasEvent {
					if moveTimer != nil {
						moveTimer.Stop()
						moveTimerCh = nil
					}
					if hasPendingMove {
						flushMove()
					}
					if eventBody.Scroll {
						p.handleMove(eventBody)
					} else {
						p.handleEvent(eventBody)
					}
					continue
				}

				if !hasPendingMove {
					break
				}

				// Check rate limit: flush at most every ~8ms
				sinceLast := time.Since(lastMoveFlush)
				interval := p.moveInterval()
				if sinceLast >= interval {
					if moveTimer != nil {
						moveTimer.Stop()
						moveTimerCh = nil
					}
					flushMove()
				} else {
					if moveTimer == nil {
						moveTimer = time.NewTimer(interval - sinceLast)
						moveTimerCh = moveTimer.C
					}
					break
				}
			}
		}
	}
}

// Close stops the background worker goroutine and releases resources.
func (p *MousepadPlugin) Close() error {
	if p.useCliclick {
		p.releaseCliclickButton()
	}
	if p.useNative && p.nativeLeftHeld.Load() {
		err := macinput.SetButton(macinput.ButtonLeft, false, 0)
		p.logNativeInputError(err)
		if err == nil {
			p.nativeLeftHeld.Store(false)
		}
	}
	p.cancel()
	p.xdotoolMu.Lock()
	if p.xdotoolIn != nil {
		_ = p.xdotoolIn.Close()
		p.xdotoolIn = nil
	}
	p.xdotoolMu.Unlock()
	p.ydotoolMu.Lock()
	if p.ydotoolConn != nil {
		_ = p.ydotoolConn.Close()
		p.ydotoolConn = nil
	}
	p.ydotoolMu.Unlock()
	return nil
}
