package mousepad

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/protocol"
)

func (p *MousepadPlugin) Handle(_ context.Context, _ device.Peer, pkt *protocol.Packet) error {
	var body MousepadBody
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		return fmt.Errorf("mousepad: decode body: %w", err)
	}
	// Every backend needs these bounds: text reaches a line-based xdotool
	// stream on X11 (a newline would inject extra commands), and deltas
	// feed the shared int32 coalescer (an out-of-range value poisons the
	// accumulator permanently).
	if len(body.Key) > maxMacInputTextBytes || strings.ContainsAny(body.Key, "\x00\r\n") {
		return fmt.Errorf("mousepad: reject invalid text input")
	}
	if !validPointerDelta(body.Dx) || !validPointerDelta(body.Dy) {
		return fmt.Errorf("mousepad: reject invalid pointer delta")
	}

	isPointerMove := (body.Dx != 0 || body.Dy != 0) && !body.Scroll && !body.SingleClick && !body.DoubleClick &&
		!body.RightClick && !body.MiddleClick && !body.SingleHold && !body.SingleRel &&
		body.Key == "" && body.SpecialKey == 0

	p.queueMu.Lock()
	if isPointerMove {
		p.moveX += body.Dx
		p.moveY += body.Dy
	} else if len(p.queue) >= maxQueuedMousepadEvents {
		// The worker drains serially at exec speed; an unbounded queue
		// lets a flooding peer grow memory without limit.
		p.queueMu.Unlock()
		p.logger.Debug("mousepad: event queue full, dropping packet")
		return nil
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

const maxMacInputTextBytes = 4096

const maxQueuedMousepadEvents = 512

func validPointerDelta(value float64) bool {
	// Oversized pointer deltas can wrap when the shared motion coalescer converts
	// them to int32 and could move the cursor unpredictably.
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= -1_000_000 && value <= 1_000_000
}

const minMoveInterval = 8 * time.Millisecond

func (p *MousepadPlugin) moveInterval() time.Duration {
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
		if p.done != nil {
			close(p.done)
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
			moveTimer = nil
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
					if len(p.queue) == 0 {
						p.queue = nil // release the drained backing array
					}
				}
				stepX := int32(p.moveX)
				stepY := int32(p.moveY)
				hasPendingMove := stepX != 0 || stepY != 0
				p.queueMu.Unlock()

				// If there's an event (click, key, etc.), flush pending move first to preserve ordering
				if hasEvent {
					if moveTimer != nil {
						moveTimer.Stop()
						moveTimer = nil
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
						moveTimer = nil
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
	// Release a held button while tool processes can still run, then close
	// the transports BEFORE waiting for the worker: a wedged ydotool socket
	// write must be unblocked by closing its conn, not waited on forever.
	p.releaseHeldButtons()
	p.ydotoolMu.Lock()
	if p.ydotoolConn != nil {
		_ = p.ydotoolConn.Close()
		p.ydotoolConn = nil
	}
	p.ydotoolMu.Unlock()
	p.xdotoolMu.Lock()
	if p.xdotoolIn != nil {
		_ = p.xdotoolIn.Close()
		p.xdotoolIn = nil
	}
	p.xdotoolMu.Unlock()
	if p.cancel != nil {
		p.cancel()
	}
	if p.done != nil {
		<-p.done
	}
	if p.mouse != nil {
		_ = p.mouse.Close()
		p.mouse = nil
	}
	if p.keyboard != nil {
		_ = p.keyboard.Close()
		p.keyboard = nil
	}
	return nil
}
