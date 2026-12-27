package leases

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// CodeLeaseIsPreparer refuses a change of a preparer's spec or memory, which
// are not the lease's own (409, qits-3601).
const CodeLeaseIsPreparer = "LEASE_IS_PREPARER"

// ResizeLeaseMemory sets a RELEASE lease's memory in place (PUT
// /leases/{id}/memory). A smaller size applies at once; a larger one when
// its target's release memory has room, while the lease keeps RUNNING with
// what it holds (ReleaseMemoryRequested says what it waits for). The runner
// applies the new limit to the running container; it is never recreated
// for it. A QUEUED lease is simply asked for the new size. Refusals: 400;
// 403 NOT_YOUR_LEASE; 404; 409 NOT_A_RELEASE_LEASE, LEASE_IS_PREPARER,
// LEASE_NOT_RUNNING.
func (c *Client) ResizeLeaseMemory(ctx context.Context, leaseID string, memoryMB int) (Lease, error) {
	op := "resize lease " + leaseID
	if memoryMB < 0 {
		return Lease{}, fmt.Errorf("leases: a lease's release memory is 0 MB or more, not %d", memoryMB)
	}
	body := struct {
		MemoryMB int `json:"memoryMb"`
	}{memoryMB}
	var l Lease
	status, err := c.do(ctx, op, http.MethodPut, "/leases/"+url.PathEscape(leaseID)+"/memory", nil, body, &l, http.StatusOK)
	if err != nil {
		return Lease{}, err
	}
	return l, checkLease(op, status, l)
}

// SetLeasePriority re-ranks a live release lease (PUT
// /leases/{id}/priority), and with it every live lease of its release
// request, its rel- work key (qits-3950). Queued work and waiting growths
// move at once; nothing that runs is stopped, and no lease is made. found
// is false when qits-system holds no such lease that waits or runs: then
// there is nothing to re-rank. Refusals: 400; 403 NOT_YOUR_LEASE; 409
// NOT_A_RELEASE_LEASE.
func (c *Client) SetLeasePriority(ctx context.Context, leaseID string, priority int) (l Lease, found bool, err error) {
	op := "re-rank lease " + leaseID
	body := struct {
		Priority int `json:"priority"`
	}{priority}
	status, err := c.do(ctx, op, http.MethodPut, "/leases/"+url.PathEscape(leaseID)+"/priority", nil, body, &l, http.StatusOK)
	if isNotFound(err) {
		return Lease{}, false, nil
	}
	if err != nil {
		return Lease{}, false, err
	}
	return l, true, checkLease(op, status, l)
}

// ReleasePreparer is the release preparers' spec and their leases, one per
// target that offers release memory (qits-3601).
type ReleasePreparer struct {
	// OwnerApp is "" when no spec was put.
	OwnerApp string `json:"ownerApp"`
	// Spec has every env value redacted; its memory limit is qits-system's
	// fixed preparer limit.
	Spec      *LeaseSpec `json:"spec"`
	SpecHash  string     `json:"specHash"`
	UpdatedAt *time.Time `json:"updatedAt"`
	// Leases are the preparers that have not ENDED.
	Leases []Lease `json:"leases"`
}

// PutReleasePreparer keeps a standing release preparer with spec on every
// target that offers release memory (PUT /release-preparer). The memory
// limit of spec is replaced by qits-system's preparer limit. Preparers of
// another spec are replaced.
func (c *Client) PutReleasePreparer(ctx context.Context, spec LeaseSpec) (ReleasePreparer, error) {
	body := struct {
		Spec LeaseSpec `json:"spec"`
	}{spec}
	var p ReleasePreparer
	_, err := c.do(ctx, "put the release preparer", http.MethodPut, "/release-preparer", nil, body, &p, http.StatusOK)
	return p, err
}

// GetReleasePreparer reads the release preparers' spec and leases.
func (c *Client) GetReleasePreparer(ctx context.Context) (ReleasePreparer, error) {
	var p ReleasePreparer
	_, err := c.do(ctx, "read the release preparer", http.MethodGet, "/release-preparer", nil, nil, &p, http.StatusOK)
	return p, err
}

// DeleteReleasePreparer removes the spec and ends every preparer.
func (c *Client) DeleteReleasePreparer(ctx context.Context) (ReleasePreparer, error) {
	var p ReleasePreparer
	_, err := c.do(ctx, "remove the release preparer", http.MethodDelete, "/release-preparer", nil, nil, &p, http.StatusOK)
	return p, err
}

// PreparerOnTarget is the preparer lease on the target with that name, if p
// holds one. The empty name finds none: a lease whose target qits-system did
// not name has it too.
func (p ReleasePreparer) PreparerOnTarget(name string) (Lease, bool) {
	if name == "" {
		return Lease{}, false
	}
	for _, l := range p.Leases {
		if l.TargetName == name || l.PinTargetName == name {
			return l, true
		}
	}
	return Lease{}, false
}

// PreparerOn is the preparer lease on targetID, if p holds one.
//
// Deprecated: use PreparerOnTarget. A target is named by its name, not by its
// UUID (qits-4866).
func (p ReleasePreparer) PreparerOn(targetID string) (Lease, bool) {
	for _, l := range p.Leases {
		if l.TargetID == targetID || l.PinTargetID == targetID {
			return l, true
		}
	}
	return Lease{}, false
}
