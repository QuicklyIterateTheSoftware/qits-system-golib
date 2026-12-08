package leases

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// LogPage is one page of a RELEASE lease's step log (qits-system's
// LeaseLogPage, qits-3408).
type LogPage struct {
	LeaseID string `json:"leaseId"`
	// Text is whole lines, each starting with docker's RFC 3339 timestamp
	// and a space and ending in a newline. stderr is joined to stdout and
	// secrets are redacted. "" when no line is after the asked instant.
	Text string `json:"text"`
	// Truncated says more of the log is there now: ask again with Next.
	// False says the page reaches the end of the log so far; a running step
	// may still write more.
	Truncated bool `json:"truncated"`
	// Next is the after of the next page. "" only when no after was asked
	// and the log is empty.
	Next string `json:"next"`
}

// LeaseLogPage reads one page of a RELEASE lease's step log (GET
// /leases/{id}/log-page): the lines after the RFC 3339 instant after, at
// most 1 MiB. "" reads from the start. Pass the page's Next as the next
// after: no line comes twice. It works while the step runs and after it
// exited, until the lease ends and the runner removes its container.
//
// Refusals, all a *Refused, for errors.Is:
//   - ErrNoStepLog (404): no such lease of this service, the lease is on no
//     target yet, or its container is not there.
//   - ErrNotAReleaseLease (409): only a RELEASE lease has a step log.
//   - ErrTargetUnavailable (409): the target's runner is not connected.
//   - ErrDockerRefused (403): the runner refused, for example a runner
//     older than qits-3372.
//
// A 400 says after is not an RFC 3339 instant; 502 (CodeDockerFailed) and
// 504 (CodeDockerTimeout) say docker or the runner failed.
func (c *Client) LeaseLogPage(ctx context.Context, leaseID, after string) (LogPage, error) {
	op := "read the step log of lease " + leaseID
	var q url.Values
	if after != "" {
		q = url.Values{"after": {after}}
	}
	var p LogPage
	status, err := c.do(ctx, op, http.MethodGet, "/leases/"+url.PathEscape(leaseID)+"/log-page", q, nil, &p, http.StatusOK)
	if err != nil {
		if r, ok := AsRefused(err); ok {
			r.logPage = true
		}
		return LogPage{}, err
	}
	if p.LeaseID == "" {
		return LogPage{}, &Refused{Op: op, Status: status, Err: errors.New("the answer names no lease"), logPage: true}
	}
	return p, nil
}

// FollowLog writes a step's log after the instant after to w, page by page,
// while qits-system says more is there (Truncated). It stops at the end of
// the log so far and returns the after of the next call. "" reads from the
// start.
//
// A caller that follows a running step polls:
//
//	after := ""
//	for {
//		after, err = system.FollowLog(ctx, id, after, w)  // keep after, even with an error
//		…                                                // ErrNoStepLog while QUEUED or GRANTED: nothing yet
//		l, _, _ := system.GetLease(ctx, id)               // or a TargetLeaseChanged
//		if l.State == leases.StateExited || l.State == leases.StateFailed {
//			after, err = system.FollowLog(ctx, id, after, w) // the tail, written before the exit
//			break                                            // then EndLease
//		}
//		… wait
//	}
//
// The contract:
//   - Pass back what it returns, also when it returns an error. That is the
//     position after the last page written whole: no line is lost or comes
//     twice. A page that w did not take is read again on the next call.
//   - Read the tail before EndLease: ending the lease removes its container,
//     and the log page is then ErrNoStepLog.
//   - The refusals are LeaseLogPage's. ErrTargetUnavailable can clear: ask
//     again later.
func (c *Client) FollowLog(ctx context.Context, leaseID, after string, w io.Writer) (string, error) {
	for {
		p, err := c.LeaseLogPage(ctx, leaseID, after)
		if err != nil {
			return after, err
		}
		if p.Text != "" {
			if _, err := io.WriteString(w, p.Text); err != nil {
				return after, fmt.Errorf("leases: writing the step log of lease %s: %w", leaseID, err)
			}
		}
		next := p.Next
		if next == "" {
			next = after
		}
		if !p.Truncated {
			return next, nil
		}
		if next == after {
			return after, &Refused{Op: "read the step log of lease " + leaseID, Status: http.StatusOK, logPage: true,
				Err: fmt.Errorf("a truncated page does not move on from %q", after)}
		}
		after = next
		if err := ctx.Err(); err != nil {
			return after, err
		}
	}
}
