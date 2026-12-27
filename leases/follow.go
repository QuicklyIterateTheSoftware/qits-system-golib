package leases

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"sync"
	"time"

	"qits.wohlben.eu/qits-integrations-golib/live"
)

// ErrNotSupported is the reason FollowLeases gives Lost while qits-system is
// older than its live stream. It is asked again each minute.
var ErrNotSupported = live.ErrNotSupported

const (
	liveLease = "lease"
	// The wait before a missed end is read again doubles from the first to the last.
	missedFirst = time.Second
	missedLast  = 30 * time.Second
	// missedTimeout bounds one such read.
	missedTimeout = 10 * time.Second
)

// FollowOptions configure FollowLeases. No two of the functions run at once.
// They hold the stream up while they run: hand long work to a goroutine.
type FollowOptions struct {
	// SlotType limits the leases to one type; "" is all of the service's own.
	SlotType SlotType
	// Lease gets a lease as it is now: each live one after every connect, then
	// each one that changed. States in between may be left out, the last one
	// never: a lease that is over comes once more, with StateEnded and its exit
	// code. The same state may come twice.
	Lease func(Lease)
	// Held answers the ids of the leases that the service believes live. It is
	// asked after each connect, so that also the end of a lease this stream
	// never named reaches Lease, as after a restart of the service. Optional:
	// the leases that came through Lease are known without it.
	Held func() []string
	// Ready is called after each connect, once Lease had every live lease. The
	// ends that were missed meanwhile are read then, and follow. Optional.
	Ready func()
	// Lost is called when the connection ends or cannot be made, with the
	// reason: until the next Ready, use another way to learn of changes.
	// ErrNotSupported: qits-system has no such stream yet. It is also called,
	// with io.EOF, each time the token expires or qits-system is deployed; the
	// stream is back a second later. Optional.
	Lost func(error)
	// Log defaults to slog.Default().
	Log *slog.Logger
}

// FollowLeases tells opts.Lease every change of this service's leases, as it
// happens, until ctx ends (GET /live, qits-5566). It connects again whenever
// the stream breaks, and loses no end of a lease over it: a lease it knew that
// is not live any more is read (GetLease) until that answers. When
// qits-system does not hold the lease any more, it comes as it was last
// known, with StateEnded and no exit code of its end.
//
// It returns nil after ctx ended, or at once an error for options that cannot
// work. No function of opts runs after it returned.
func (c *Client) FollowLeases(ctx context.Context, opts FollowOptions) error {
	if opts.Lease == nil {
		return errors.New("leases: FollowOptions needs Lease")
	}
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	u := c.base + "/live"
	if opts.SlotType != "" {
		u += "?" + url.Values{"slotType": {string(opts.SlotType)}}.Encode()
	}
	ctx, cancel := context.WithCancel(ctx)
	f := &follower{c: c, opts: opts, live: map[string]Lease{}, stop: func() {}}
	defer f.reads.Wait()
	defer cancel()
	return live.Listen(ctx, live.ListenOptions{
		URL: u, HTTP: c.http, Log: opts.Log,
		Frame: func(m live.Message) { f.frame(ctx, m) },
		Ready: func(s live.State) { f.ready(ctx, s) },
		Lost:  f.lost,
	})
}

type follower struct {
	c     *Client
	opts  FollowOptions
	reads sync.WaitGroup

	mu   sync.Mutex       // held while a function of opts runs
	live map[string]Lease // the leases whose end is still to be told, as last known
	stop context.CancelFunc
}

func (f *follower) frame(ctx context.Context, m live.Message) {
	if m.Kind != liveLease {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if m.Gone {
		f.readEnds(ctx, []string{m.ID})
		return
	}
	var l Lease
	if err := json.Unmarshal(m.Row, &l); err != nil || l.ID == "" {
		f.opts.Log.Error("a lease on qits-system's live stream is not readable", "lease", m.ID, "error", err)
		return
	}
	f.tell(l)
}

// tell needs mu.
func (f *follower) tell(l Lease) {
	if l.State.Live() {
		f.live[l.ID] = l
	} else {
		delete(f.live, l.ID)
	}
	f.opts.Lease(l)
}

func (f *follower) ready(ctx context.Context, state live.State) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.opts.Held != nil {
		for _, id := range f.opts.Held() {
			if _, known := f.live[id]; !known && id != "" && !state.Has(liveLease, id) {
				f.live[id] = Lease{ID: id}
			}
		}
	}
	var missed []string
	for id := range f.live {
		if !state.Has(liveLease, id) {
			missed = append(missed, id)
		}
	}
	if f.opts.Ready != nil {
		f.opts.Ready()
	}
	f.readEnds(ctx, missed)
}

func (f *follower) lost(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stop() // the next ready finds what is still missing
	f.stop = func() {}
	if f.opts.Lost != nil {
		f.opts.Lost(err)
	}
}

// readEnds needs mu. It reads the leases that are not live any more, in the
// background, until each was answered or the connection is lost.
func (f *follower) readEnds(ctx context.Context, ids []string) {
	if len(ids) == 0 {
		return
	}
	before := f.stop
	ctx, stop := context.WithCancel(ctx)
	f.stop = func() { stop(); before() }
	f.reads.Go(func() {
		for wait := missedFirst; ; wait = min(2*wait, missedLast) {
			var failed []string
			for _, id := range ids {
				if !f.readEnd(ctx, id) {
					failed = append(failed, id)
				}
			}
			if ids = failed; len(ids) == 0 {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	})
}

// readEnd reports whether the lease is dealt with.
func (f *follower) readEnd(ctx context.Context, id string) bool {
	one, cancel := context.WithTimeout(ctx, missedTimeout)
	l, found, err := f.c.GetLease(one, id)
	cancel()
	f.mu.Lock()
	defer f.mu.Unlock()
	last, waits := f.live[id]
	switch {
	case ctx.Err() != nil:
		return false
	case !waits:
		return true // the stream told it meanwhile
	case err != nil:
		f.opts.Log.Warn("the end of a lease cannot be read; it is tried again", "lease", id, "error", err)
		return false
	case !found:
		last.State = StateEnded
		f.tell(last)
	case !l.State.Live():
		f.tell(l)
	}
	// Live: it is newer than the state, and its changes come on the stream.
	return true
}
