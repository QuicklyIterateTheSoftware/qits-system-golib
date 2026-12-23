package leases

import (
	"context"
	"errors"
	"net/http"
	"net/url"
)

// Claim is what ClaimLease sends (qits-4754).
type Claim struct {
	// Claimant is the id of the CLI installation. Keep it secret and keep it:
	// every report needs it, and no answer shows it.
	Claimant string `json:"claimant"`
	// Host is the name of the machine the container runs on.
	Host string `json:"host"`
}

// ClaimedLease is a claimed ADHOC lease with its spec, unredacted: its env
// carries secrets. The spec holds an image of the platform's own registry, env,
// user and limits, and nothing else. Give Env to the container as its
// environment only, never to the docker client's own, and add no mount,
// privilege, device or network because of anything in the spec.
type ClaimedLease struct {
	Lease Lease     `json:"lease"`
	Spec  LeaseSpec `json:"spec"`
}

// Report is what ReportLease sends (qits-4754).
type Report struct {
	// Claimant is the claim's.
	Claimant string `json:"claimant"`
	// State is StateRunning, StateExited, StateFailed or StateEnded.
	State LeaseState `json:"state"`
	// Detail is a reason; qits-system cuts it to 2000 characters.
	Detail string `json:"detail,omitempty"`
	// ExitCode is the container's, once it ended.
	ExitCode *int `json:"exitCode,omitempty"`
}

// ClaimLease claims an ADHOC lease and gets its spec (POST
// /leases/{id}/claim). Only the lease's holder may, with the token they
// got by signing in: a token of a service, an agent or a desk, or one exchanged
// for the holder, is refused with CodeNotYourLease (or for its role). The same claimant may
// claim again while the lease is GRANTED or RUNNING and gets the same answer.
//
// Refusals: CodeLeaseClaimed (another installation has it), CodeLeaseEnding,
// CodeLeaseNotRunning (its container EXITED or FAILED), CodeLeaseEnded (it is
// over: ask for a new lease) and CodeNotAnAdhocLease.
func (c *Client) ClaimLease(ctx context.Context, id string, claim Claim) (ClaimedLease, error) {
	op := "claim lease " + id
	var got ClaimedLease
	status, err := c.do(ctx, op, http.MethodPost, "/leases/"+url.PathEscape(id)+"/claim", nil, claim, &got, http.StatusOK)
	if err != nil {
		return ClaimedLease{}, err
	}
	if err := checkLease(op, status, got.Lease); err != nil {
		return ClaimedLease{}, err
	}
	if got.Spec.Image == "" {
		return ClaimedLease{}, &Refused{Op: op, Status: status, Err: errors.New("the answer has no spec")}
	}
	return got, nil
}

// ReportLease says what a claimed ADHOC lease's container does (POST
// /leases/{id}/report). Repeat StateRunning while it runs: without a report
// for 10 minutes (qits-system's setting) the lease ends.
//
// Read the answer's State. StateEnding means the owner wants it gone: stop the
// container and report StateEnded. CodeLeaseEnded means the lease is over:
// stop the container. CodeLeaseClaimed and CodeLeaseNotClaimed mean this
// claimant does not hold it.
func (c *Client) ReportLease(ctx context.Context, id string, report Report) (Lease, error) {
	op := "report on lease " + id
	var l Lease
	status, err := c.do(ctx, op, http.MethodPost, "/leases/"+url.PathEscape(id)+"/report", nil, report, &l, http.StatusOK)
	if err != nil {
		return Lease{}, err
	}
	return l, checkLease(op, status, l)
}
