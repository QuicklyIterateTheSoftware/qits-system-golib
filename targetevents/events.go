// Package targetevents holds qits-system's two events a lease owner listens
// for, TargetLeaseChanged and TargetLoginChanged, field for field as
// qits-system publishes them (eu.wohlben.qits.system.targets.events).
//
// The payload holds every field but EventID and OccurredAt, which travel in
// the frame. A null or absent text is "", a null number nil.
package targetevents

import (
	"fmt"
	"time"

	eventstream "qits.wohlben.eu/qits-eventstream-golib"
)

// The events' names on the bus.
const (
	NameTargetLeaseChanged = "TargetLeaseChanged"
	NameTargetLoginChanged = "TargetLoginChanged"
)

// TargetLeaseChanged says a lease's state moved, its detail changed with the
// state held, or its OOM kills rose. Owners also reconcile from the lease
// list, so a lost event only delays them.
type TargetLeaseChanged struct {
	EventID  string `json:"-"`
	LeaseID  string `json:"leaseId"`
	OwnerApp string `json:"ownerApp"`
	OwnerRef string `json:"ownerRef"`
	SlotType string `json:"slotType"`
	// TargetID is "" while the lease is QUEUED, and always for an ADHOC lease.
	TargetID string `json:"targetId"`
	State    string `json:"state"`
	// ExitCode is set for EXITED.
	ExitCode *int `json:"exitCode"`
	// Detail says why a lease waits, what it does, or why it failed.
	Detail string `json:"detail"`
	// OOMKills is the lease's count as last reported; nil before one.
	OOMKills *int64 `json:"oomKills"`
	// OOMScope is LEASE or NODE; "" while nothing was killed.
	OOMScope   string    `json:"oomScope"`
	OccurredAt time.Time `json:"-"`
	// ProjectID is the SLUG of the lease's project; "" for a lease no project owns.
	ProjectID string `json:"projectId"`
	// TargetName is the target's name; "" while QUEUED or when the target is gone.
	TargetName string `json:"targetName"`
	// OOMKilled is docker's State.OOMKilled of the lease's exited container
	// (qits-3408): with ExitCode it tells a step that failed from one the
	// OOM killer stopped. nil until a runner reported it.
	OOMKilled *bool `json:"oomKilled"`
	// MemoryLimitBytes is the container's memory limit as its runner last
	// applied and reported it; nil until a runner reported one.
	MemoryLimitBytes *int64 `json:"memoryLimitBytes"`
	// Holder is the person an ADHOC lease is for, Host the machine that
	// claimed it (qits-4754); "" on any other type.
	Holder string `json:"holder"`
	Host   string `json:"host"`
}

// TargetLoginChanged says a harness's sign-in on a target changed: PRESENT,
// ABSENT or UNKNOWN.
type TargetLoginChanged struct {
	EventID    string `json:"-"`
	TargetID   string `json:"targetId"`
	TargetName string `json:"targetName"`
	Claude     string `json:"claude"`
	Kimi       string `json:"kimi"`
	// Agy is the Antigravity CLI's sign-in; "" from a qits-system that
	// predates it, which a reader treats as UNKNOWN.
	Agy string `json:"agy"`
	// CheckedAt is the runner's probe instant, ISO-8601, as it reported it.
	CheckedAt  string    `json:"checkedAt"`
	OccurredAt time.Time `json:"-"`
}

// LeaseChanged decodes a TargetLeaseChanged frame.
func LeaseChanged(f eventstream.Frame) (TargetLeaseChanged, error) {
	var e TargetLeaseChanged
	if err := decode(f, NameTargetLeaseChanged, &e); err != nil {
		return TargetLeaseChanged{}, err
	}
	e.EventID, e.OccurredAt = f.ID, f.OccurredAt
	return e, nil
}

// LoginChanged decodes a TargetLoginChanged frame.
func LoginChanged(f eventstream.Frame) (TargetLoginChanged, error) {
	var e TargetLoginChanged
	if err := decode(f, NameTargetLoginChanged, &e); err != nil {
		return TargetLoginChanged{}, err
	}
	e.EventID, e.OccurredAt = f.ID, f.OccurredAt
	return e, nil
}

func decode(f eventstream.Frame, name string, v any) error {
	if f.Name != name {
		return fmt.Errorf("targetevents: frame %s is a %q, not a %s", f.ID, f.Name, name)
	}
	return f.Decode(v)
}
