package bluetooth

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/log"
)

type fakeRegistrar struct {
	mu sync.Mutex

	exportErr     error
	registerErr   error
	unregisterErr error
	watchErr      error

	failRegisters int

	registerCalls   int
	unregisterCalls int
	exportCalls     int
	unexportCalls   int

	registerCh      chan struct{}
	changes         chan bool
	unregisterBlock <-chan struct{}

	status    Status
	statusErr error
}

func (f *fakeRegistrar) Export(*profile) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.exportCalls++
	return f.exportErr
}

func (f *fakeRegistrar) Register(_ context.Context) error {
	f.mu.Lock()
	f.registerCalls++
	fail := f.failRegisters > 0
	if fail {
		f.failRegisters--
	}
	err := f.registerErr
	ch := f.registerCh
	f.mu.Unlock()

	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	if fail {
		return errors.New("register failed")
	}
	return err
}

func (f *fakeRegistrar) Unregister(ctx context.Context) error {
	f.mu.Lock()
	f.unregisterCalls++
	block := f.unregisterBlock
	err := f.unregisterErr
	f.mu.Unlock()

	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}

func (f *fakeRegistrar) Unexport() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unexportCalls++
	return nil
}

func (f *fakeRegistrar) WatchOwner(context.Context) (<-chan bool, func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.watchErr != nil {
		return nil, nil, f.watchErr
	}
	if f.changes == nil {
		f.changes = make(chan bool, 8)
	}
	return f.changes, func() {}, nil
}

func (f *fakeRegistrar) Dial(context.Context, string) error { return nil }

func (f *fakeRegistrar) Status(context.Context) (Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status, f.statusErr
}

func (f *fakeRegistrar) Close() error { return nil }

func (f *fakeRegistrar) counts() (register, unregister, export, unexport int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.registerCalls, f.unregisterCalls, f.exportCalls, f.unexportCalls
}

func newTestManager(reg *fakeRegistrar) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		logger:            log.Nop(),
		platform:          reg,
		links:             make(map[string]*Link),
		pending:           make(map[string]chan *Link),
		abandoned:         make(map[string]chan *Link),
		connectLocks:      make(map[string]*connectLockEntry),
		done:              make(chan struct{}),
		ownerPresent:      true,
		lifecycleCtx:      ctx,
		lifecycleCancel:   cancel,
		retryBase:         time.Millisecond,
		unregisterTimeout: 20 * time.Millisecond,
		closeSettle:       20 * time.Millisecond,
	}
}

func TestHandleOwnerLossClearsLinksAndAvailability(t *testing.T) {
	m := newTestManager(&fakeRegistrar{})
	defer m.Close()
	m.available = true

	left, right := net.Pipe()
	defer right.Close()
	m.links["AA:BB:CC:DD:EE:FF"] = &Link{Conn: left}
	wait := make(chan *Link, 1)
	m.pending["AA:BB:CC:DD:EE:FF"] = wait

	m.handleOwnerLoss()

	if m.Available() {
		t.Fatal("manager still reports available after owner loss")
	}
	if got := len(m.links); got != 0 {
		t.Fatalf("links after owner loss = %d, want 0", got)
	}
	if got := len(m.pending); got != 0 {
		t.Fatalf("pending after owner loss = %d, want 0", got)
	}
	select {
	case link := <-wait:
		if link != nil {
			t.Fatal("pending dial received a link after owner loss")
		}
	default:
		t.Fatal("pending dial was not failed")
	}
	_ = right.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := right.Read(make([]byte, 1)); err == nil {
		t.Fatal("link was not closed on owner loss")
	}
}

func TestOwnerReturnReregistersOnce(t *testing.T) {
	reg := &fakeRegistrar{
		changes:    make(chan bool, 4),
		registerCh: make(chan struct{}, 4),
	}
	m := newTestManager(reg)
	defer m.Close()
	m.available = false
	m.startOwnerWatch()

	reg.changes <- true
	select {
	case <-reg.registerCh:
	case <-time.After(time.Second):
		t.Fatal("owner return did not attempt registration")
	}
	if !m.Available() {
		t.Fatal("manager not available after successful re-registration")
	}

	reg.changes <- true
	select {
	case <-reg.registerCh:
		t.Fatal("duplicate owner return registered the profile again")
	case <-time.After(50 * time.Millisecond):
	}
	if register, _, _, _ := reg.counts(); register != 1 {
		t.Fatalf("register calls = %d, want 1", register)
	}
}

func TestOwnerReturnRetriesWithBackoff(t *testing.T) {
	reg := &fakeRegistrar{
		changes:       make(chan bool, 4),
		registerCh:    make(chan struct{}, 8),
		failRegisters: 2,
	}
	m := newTestManager(reg)
	defer m.Close()
	m.available = false
	m.startOwnerWatch()

	reg.changes <- true
	for attempt := 1; attempt <= 3; attempt++ {
		select {
		case <-reg.registerCh:
		case <-time.After(time.Second):
			t.Fatalf("missing registration attempt %d", attempt)
		}
	}
	if !m.Available() {
		t.Fatal("manager not available after retry succeeded")
	}
	if register, _, _, _ := reg.counts(); register != 3 {
		t.Fatalf("register calls = %d, want 3", register)
	}
}

func TestCloseStopsReregistration(t *testing.T) {
	reg := &fakeRegistrar{
		changes:       make(chan bool, 4),
		registerCh:    make(chan struct{}, 8),
		failRegisters: 100,
	}
	m := newTestManager(reg)
	m.retryBase = 20 * time.Millisecond
	m.available = false
	m.startOwnerWatch()

	reg.changes <- true
	select {
	case <-reg.registerCh:
	case <-time.After(time.Second):
		t.Fatal("owner return did not attempt registration")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	before, _, _, _ := reg.counts()
	time.Sleep(80 * time.Millisecond)
	after, _, _, _ := reg.counts()
	if after != before {
		t.Fatalf("registration continued after Close: %d -> %d", before, after)
	}
	if m.Available() {
		t.Fatal("manager still reports available after Close")
	}
}

func TestCloseBoundsUnregister(t *testing.T) {
	block := make(chan struct{})
	reg := &fakeRegistrar{unregisterBlock: block}
	m := newTestManager(reg)
	m.unregisterTimeout = 20 * time.Millisecond

	start := time.Now()
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("Close took %v, want bounded unregister", elapsed)
	}
	close(block)
	if _, unregister, _, unexport := reg.counts(); unregister != 1 || unexport != 1 {
		t.Fatalf("unregister/unexport calls = %d/%d, want 1/1", unregister, unexport)
	}
}

func TestConcurrentCloseAndRelease(t *testing.T) {
	m := newTestManager(&fakeRegistrar{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = m.Close()
	}()
	go func() {
		defer wg.Done()
		m.handleOwnerLoss()
	}()
	wg.Wait()
	if m.Available() {
		t.Fatal("manager still reports available after concurrent close/release")
	}
}
