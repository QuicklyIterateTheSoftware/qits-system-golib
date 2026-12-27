package leases

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"qits.wohlben.eu/qits-integrations-golib/live"
)

// liveSystem is a qits-system of one owner: its live stream and getLease.
type liveSystem struct {
	t   *testing.T
	url string

	mu       sync.Mutex
	rows     map[string]Lease
	hub      *live.Hub // nil: it has no stream
	stop     context.CancelFunc
	failGets int
	gets     []string
	query    string
}

func newLiveSystem(t *testing.T, rows ...Lease) *liveSystem {
	s := &liveSystem{t: t, rows: map[string]Lease{}, stop: func() {}}
	for _, l := range rows {
		s.rows[l.ID] = l
	}
	srv := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { s.deploy(false) })
	s.url = srv.URL
	return s
}

// deploy ends the open streams and starts another qits-system, with the stream or without.
func (s *liveSystem) deploy(stream bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stop()
	s.hub = nil
	if stream {
		ctx, stop := context.WithCancel(context.Background())
		s.hub, s.stop = live.NewHub(ctx, live.Options{}), stop
	}
}

func (s *liveSystem) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	hub := s.hub
	id, get := strings.CutPrefix(r.URL.Path, "/system/api/leases/")
	l, found := s.rows[id]
	fail := get && s.failGets > 0
	if fail {
		s.failGets--
	}
	if get {
		s.gets = append(s.gets, id)
	} else {
		s.query = r.URL.RawQuery
	}
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case fail:
		w.WriteHeader(http.StatusServiceUnavailable)
	case get && !found:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"code":"NO_SUCH_LEASE"}`))
	case get:
		_ = json.NewEncoder(w).Encode(l)
	case r.URL.Path != "/system/api/live" || hub == nil:
		w.WriteHeader(http.StatusNotFound)
	default:
		err := hub.Serve(w, r, live.Subscription{Sees: func(live.Frame) bool { return true },
			State: func(context.Context) (out []live.Frame, _ error) {
				s.mu.Lock()
				defer s.mu.Unlock()
				for _, l := range s.rows {
					if l.State.Live() {
						out = append(out, live.Frame{Kind: "lease", ID: l.ID, Row: l})
					}
				}
				return out, nil
			}})
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}
}

// put writes a lease and, with a stream, tells it.
func (s *liveSystem) put(l Lease) {
	s.mu.Lock()
	s.rows[l.ID] = l
	hub := s.hub
	s.mu.Unlock()
	if hub != nil {
		hub.Publish(live.Frame{Kind: "lease", ID: l.ID, Row: l})
	}
}

// followed is what a service that follows its leases is told, in order.
type followed struct {
	t    *testing.T
	told chan any // a Lease, "ready" or an error
	stop func()
}

func follow(t *testing.T, s *liveSystem, opts FollowOptions) *followed {
	c, err := New(Options{URL: s.url, Client: &http.Client{Timeout: time.Second}})
	if err != nil {
		t.Fatal(err)
	}
	f := &followed{t: t, told: make(chan any, 100)}
	opts.Lease = func(l Lease) { f.told <- l }
	opts.Ready = func() { f.told <- "ready" }
	opts.Lost = func(err error) { f.told <- err }
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- c.FollowLeases(ctx, opts) }()
	f.stop = sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("FollowLeases = %v", err)
		}
		close(f.told) // a function called after the return panics here
	})
	t.Cleanup(f.stop)
	return f
}

func (f *followed) next() any {
	f.t.Helper()
	select {
	case v := <-f.told:
		return v
	case <-time.After(10 * time.Second):
		f.t.Fatal("nothing was told")
		return nil
	}
}

func (f *followed) lease(id string, state LeaseState) Lease {
	f.t.Helper()
	v := f.next()
	l, ok := v.(Lease)
	if !ok || l.ID != id || l.State != state {
		f.t.Fatalf("told %+v, want lease %s %s", v, id, state)
	}
	return l
}

func (f *followed) ready() {
	f.t.Helper()
	if v := f.next(); v != "ready" {
		f.t.Fatalf("told %+v, want ready", v)
	}
}

func (f *followed) lost() error {
	f.t.Helper()
	v := f.next()
	err, ok := v.(error)
	if !ok {
		f.t.Fatalf("told %+v, want lost", v)
	}
	return err
}

func leaseIn(id string, state LeaseState) Lease {
	return Lease{ID: id, OwnerRef: "ref-" + id, SlotType: SlotRelease, State: state}
}

func ended(id string, code int) Lease {
	l := leaseIn(id, StateEnded)
	l.ExitCode = &code
	return l
}

func TestFollowLeasesTellsEachChangeAndTheEnd(t *testing.T) {
	s := newLiveSystem(t, leaseIn("l-1", StateQueued))
	s.deploy(true)
	f := follow(t, s, FollowOptions{SlotType: SlotRelease})
	f.lease("l-1", StateQueued)
	f.ready()
	l := leaseIn("l-1", StateRunning)
	limit := int64(512 * MB)
	l.MemoryLimitBytes = &limit
	s.put(l)
	if got := f.lease("l-1", StateRunning); got.MemoryLimitBytes == nil || *got.MemoryLimitBytes != limit {
		t.Fatalf("told %+v, want the applied limit", got)
	}
	s.put(ended("l-1", 137))
	if got := f.lease("l-1", StateEnded); got.ExitCode == nil || *got.ExitCode != 137 {
		t.Fatalf("told %+v, want exit code 137", got)
	}
	f.stop()
	if s.query != "slotType=RELEASE" || len(s.gets) != 0 {
		t.Fatalf("asked with %q and read %v", s.query, s.gets)
	}
}

func TestFollowLeasesTellsTheEndsItMissed(t *testing.T) {
	s := newLiveSystem(t, leaseIn("l-1", StateRunning), ended("l-9", 4))
	s.deploy(true)
	// l-9 ended before the service came up again; it still believes it live.
	f := follow(t, s, FollowOptions{Held: func() []string { return []string{"l-9", "l-1"} }})
	f.lease("l-1", StateRunning)
	f.ready()
	if got := f.lease("l-9", StateEnded); got.ExitCode == nil || *got.ExitCode != 4 {
		t.Fatalf("told %+v, want exit code 4", got)
	}

	s.deploy(false)
	f.lost()
	s.mu.Lock()
	s.rows["l-1"], s.rows["l-2"] = ended("l-1", 3), leaseIn("l-2", StateGranted)
	s.failGets = 1 // the first read of the missed end fails
	s.mu.Unlock()
	s.deploy(true)
	for {
		v := f.next()
		if _, away := v.(error); away {
			continue
		}
		if l, ok := v.(Lease); !ok || l.ID != "l-2" || l.State != StateGranted {
			t.Fatalf("told %+v, want l-2 GRANTED", v)
		}
		break
	}
	f.ready()
	// l-9 is asked for again and again, as Held says; both ends come, in any order.
	codes := map[string]int{}
	for len(codes) < 2 {
		l, ok := f.next().(Lease)
		if !ok || l.State != StateEnded || l.ExitCode == nil {
			t.Fatalf("told %+v, want a missed end", l)
		}
		codes[l.ID] = *l.ExitCode
	}
	if codes["l-1"] != 3 || codes["l-9"] != 4 {
		t.Fatalf("the missed ends = %v", codes)
	}
}

func TestFollowLeasesEndsALeaseQitsSystemDoesNotHoldAnyMore(t *testing.T) {
	s := newLiveSystem(t, leaseIn("l-1", StateRunning))
	s.deploy(true)
	f := follow(t, s, FollowOptions{})
	f.lease("l-1", StateRunning)
	f.ready()
	s.deploy(false)
	f.lost()
	s.mu.Lock()
	delete(s.rows, "l-1")
	s.mu.Unlock()
	s.deploy(true)
	for v := f.next(); v != "ready"; v = f.next() {
		if _, away := v.(error); !away {
			t.Fatalf("told %+v before ready", v)
		}
	}
	if got := f.lease("l-1", StateEnded); got.OwnerRef != "ref-l-1" || got.ExitCode != nil {
		t.Fatalf("told %+v, want it as last known", got)
	}
}

func TestFollowLeasesOfAnOlderQitsSystem(t *testing.T) {
	s := newLiveSystem(t)
	f := follow(t, s, FollowOptions{})
	if err := f.lost(); !errors.Is(err, ErrNotSupported) {
		t.Fatalf("lost with %v, want ErrNotSupported", err)
	}
	f.stop()
	c, _ := New(Options{URL: s.url, Client: http.DefaultClient})
	if err := c.FollowLeases(t.Context(), FollowOptions{}); err == nil {
		t.Fatal("options without Lease were taken")
	}
}
