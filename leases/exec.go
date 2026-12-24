package leases

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"
)

// ExecState is the state of a command in a RELEASE lease (qits-3601).
type ExecState string

// The command states. RUNNING is the one live state.
const (
	ExecRunning   ExecState = "RUNNING"
	ExecExited    ExecState = "EXITED"    // ExitCode says how
	ExecFailed    ExecState = "FAILED"    // its shell died, its container was recreated, or its lease stopped
	ExecCancelled ExecState = "CANCELLED" // CancelExec ended it
)

// StartExec is what StartExec sends: Argv or Script, exactly one of them.
type StartExec struct {
	// Argv is the command as an argv.
	Argv []string `json:"argv,omitempty"`
	// Script is the command as a shell script: run by bash where the image
	// has it, else sh.
	Script string `json:"script,omitempty"`
	// Env is the environment of this command alone. qits-system never
	// stores, logs or shows its values; a secret variable's value is
	// redacted from the log.
	Env map[string]string `json:"env,omitempty"`
	// Workdir is where it runs, an absolute path. "" is the default:
	// /work/<WorkKey>, the same directory in a request's lease and in a
	// preparer (a request's lease sees it at /workspace too); /tmp in a
	// preparer for no request.
	Workdir string `json:"workdir,omitempty"`
	// WorkKey is, in a preparer, the request the command works for
	// (rel-<request>); its volume must be held (HoldWorkVolume). One command
	// at a time runs for each request. "" in a preparer: a command for no
	// request. In a request's lease: "" or that lease's own.
	WorkKey string `json:"workKey,omitempty"`
	// Key is the caller's own key for this start (see CheckExecKey), unique
	// in the lease. A start with a key a command of the lease holds already
	// starts nothing and answers that command, whatever this one asks: a
	// start repeated after a timeout or a restart finds the first one. Only
	// a command that never reached its runner (FAILED, no StartedAt) gives
	// its key up. "": always a new command.
	Key string `json:"key,omitempty"`
	// SecretFiles hands the variables the runner names secret (QITS_TOKEN and
	// the like) to the command as files, never in its environment
	// (qits-3510): each is written to /dev/shm/qits-exec.<execId>/<KEY>
	// (0400) and the command gets <KEY>_FILE naming it. Only a runner that
	// reports releaseIsolation is sent one, else 409
	// CodeReleaseIsolationUnsupported. false is left out of the body: every
	// variable in the environment.
	SecretFiles bool `json:"secretFiles,omitempty"`
}

// Exec is one command in a RELEASE lease, as qits-system answers it (its
// LeaseExec schema).
type Exec struct {
	ID      string   `json:"id"`
	LeaseID string   `json:"leaseId"`
	WorkKey string   `json:"workKey"`
	Argv    []string `json:"argv"`
	EnvKeys []string `json:"envKeys"`
	Workdir string   `json:"workdir"`
	// Key is the caller's key for its start; "" for none.
	Key      string    `json:"key"`
	State    ExecState `json:"state"`
	ExitCode *int      `json:"exitCode"`
	// OOMKilled says the kernel's OOM killer ended it: exit 137 while the
	// lease's OOM kill count rose. nil while it runs.
	OOMKilled *bool      `json:"oomKilled"`
	Detail    string     `json:"detail"`
	CreatedAt time.Time  `json:"createdAt"`
	StartedAt *time.Time `json:"startedAt"`
	EndedAt   *time.Time `json:"endedAt"`
}

// ExecLogPage is one page of a command's log.
type ExecLogPage struct {
	ExecID string `json:"execId"`
	// Text is at most 256 KiB, whole lines while more follows, stdout and
	// stderr joined, secrets redacted as ***.
	Text string `json:"text"`
	// Cursor is the byte offset after this page: pass it back.
	Cursor int64 `json:"cursor"`
	// Truncated says more of the log is there now. False: the page reaches
	// the end so far; a running command may write more.
	Truncated bool `json:"truncated"`
}

// The command refusal codes (qits-3601).
const (
	CodeExecLimit       = "EXEC_LIMIT"        // 409: the lease runs as many commands as it may
	CodeExecBusy        = "EXEC_BUSY"         // 409: in a preparer, a command for that request runs
	CodeExecRefused     = "EXEC_REFUSED"      // 409: the runner refused the command
	CodeNoSuchExec      = "NO_SUCH_EXEC"      // 404: no such command in the lease
	CodeExecLogWithheld = "EXEC_LOG_WITHHELD" // 409: started with a secret its runner lost: no log
	CodeLeaseIsPreparer = "LEASE_IS_PREPARER" // 409: a preparer's spec and memory are not the lease's
)

// ErrExecBusy and ErrExecLimit, for errors.Is: wait for a command to end.
var (
	ErrExecBusy  = errors.New("leases: a command for that request still runs")
	ErrExecLimit = errors.New("leases: the lease runs as many commands as it may")
)

// StartExec starts a command in a RUNNING RELEASE lease (POST
// /leases/{id}/execs); it runs on in the background. With a Key the lease
// holds already it answers that command (200) and starts nothing. Refusals, as a
// *Refused: 400 for a malformed start; 403 NOT_YOUR_LEASE; 404; 409
// NOT_A_RELEASE_LEASE, LEASE_NOT_RUNNING, EXEC_LIMIT, EXEC_BUSY,
// EXEC_REFUSED, TARGET_UNAVAILABLE; 502 DOCKER_FAILED. A 504 DOCKER_TIMEOUT
// says the runner did not answer: the command may run, so read ListExecs.
func (c *Client) StartExec(ctx context.Context, leaseID string, req StartExec) (Exec, error) {
	op := "start a command in lease " + leaseID
	if (len(req.Argv) == 0) == (req.Script == "") {
		return Exec{}, fmt.Errorf("leases: a command is an argv or a script, exactly one of them")
	}
	if req.WorkKey != "" {
		if err := CheckReleaseWorkKey(req.WorkKey); err != nil {
			return Exec{}, err
		}
	}
	if req.Key != "" {
		if err := CheckExecKey(req.Key); err != nil {
			return Exec{}, err
		}
	}
	var e Exec
	status, err := c.do(ctx, op, http.MethodPost, execs(leaseID), nil, req, &e, http.StatusCreated, http.StatusOK)
	if err != nil {
		return Exec{}, err
	}
	return e, checkExec(op, status, e)
}

// execKey is a start's key as qits-system takes it.
var execKey = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// CheckExecKey refuses a start key qits-system would answer 400: 1 to 128
// of A-Z, a-z, 0-9, '.', '_' and '-'.
func CheckExecKey(key string) error {
	if !execKey.MatchString(key) {
		return fmt.Errorf("leases: a command's key is 1 to 128 of [A-Za-z0-9._-], not %q", key)
	}
	return nil
}

// ListExecs answers the lease's commands, oldest first, their states read
// from the runner (GET /leases/{id}/execs).
func (c *Client) ListExecs(ctx context.Context, leaseID string) ([]Exec, error) {
	var list []Exec
	_, err := c.do(ctx, "list the commands of lease "+leaseID, http.MethodGet, execs(leaseID), nil, nil, &list, http.StatusOK)
	return list, err
}

// FindExecs answers the lease's commands started with key, their states
// read from the runner (GET /leases/{id}/execs?key=, qits-3545): none or one,
// as a key is unique in its lease. A preparer runs thousands of commands, so
// look one up by its key rather than with ListExecs. A qits-system older than
// the key filter answers every command; FindExecs keeps only key's.
func (c *Client) FindExecs(ctx context.Context, leaseID, key string) ([]Exec, error) {
	if err := CheckExecKey(key); err != nil {
		return nil, err
	}
	var list []Exec
	q := url.Values{"key": {key}}
	_, err := c.do(ctx, "find command "+key+" of lease "+leaseID, http.MethodGet, execs(leaseID), q, nil, &list, http.StatusOK)
	if err != nil {
		return nil, err
	}
	found := list[:0]
	for _, e := range list {
		if e.Key == key {
			found = append(found, e)
		}
	}
	return found, nil
}

// GetExec reads one command, its state from the runner (GET
// /leases/{id}/execs/{execId}). found is false on a 404.
func (c *Client) GetExec(ctx context.Context, leaseID, execID string) (e Exec, found bool, err error) {
	op := "read command " + execID
	status, err := c.do(ctx, op, http.MethodGet, execs(leaseID)+"/"+url.PathEscape(execID), nil, nil, &e, http.StatusOK)
	if isNotFound(err) {
		return Exec{}, false, nil
	}
	if err != nil {
		return Exec{}, false, err
	}
	return e, true, checkExec(op, status, e)
}

// CancelExec cancels a running command: TERM to its process group, KILL 10 s
// later (POST /leases/{id}/execs/{execId}/cancel). One that ended is
// answered as it is.
func (c *Client) CancelExec(ctx context.Context, leaseID, execID string) (Exec, error) {
	op := "cancel command " + execID
	var e Exec
	status, err := c.do(ctx, op, http.MethodPost, execs(leaseID)+"/"+url.PathEscape(execID)+"/cancel", nil, nil, &e, http.StatusOK)
	if err != nil {
		return Exec{}, err
	}
	return e, checkExec(op, status, e)
}

// ExecLogPage reads one page of a command's log from byte cursor (GET
// /leases/{id}/execs/{execId}/log-page?cursor=). 0 reads from the start;
// pass the page's Cursor back. The log is read while the lease runs.
// Refusals: 404 NO_SUCH_EXEC; 409 LEASE_NOT_RUNNING, EXEC_LOG_WITHHELD,
// TARGET_UNAVAILABLE; 502; 504.
func (c *Client) ExecLogPage(ctx context.Context, leaseID, execID string, cursor int64) (ExecLogPage, error) {
	op := "read the log of command " + execID
	var p ExecLogPage
	q := url.Values{"cursor": {strconv.FormatInt(cursor, 10)}}
	status, err := c.do(ctx, op, http.MethodGet, execs(leaseID)+"/"+url.PathEscape(execID)+"/log-page", q, nil, &p, http.StatusOK)
	if err != nil {
		return ExecLogPage{}, err
	}
	if p.ExecID == "" {
		return ExecLogPage{}, &Refused{Op: op, Status: status, Err: errors.New("the answer names no command")}
	}
	return p, nil
}

// FollowExecLog writes a command's log from cursor to w, page by page,
// while more is there, and returns the cursor for the next call. Pass it
// back, also with an error: no byte is lost or comes twice.
func (c *Client) FollowExecLog(ctx context.Context, leaseID, execID string, cursor int64, w io.Writer) (int64, error) {
	for {
		p, err := c.ExecLogPage(ctx, leaseID, execID, cursor)
		if err != nil {
			return cursor, err
		}
		if p.Text != "" {
			if _, err := io.WriteString(w, p.Text); err != nil {
				return cursor, fmt.Errorf("leases: writing the log of command %s: %w", execID, err)
			}
		}
		if !p.Truncated {
			return p.Cursor, nil
		}
		if p.Cursor <= cursor {
			return cursor, &Refused{Op: "read the log of command " + execID, Status: http.StatusOK,
				Err: fmt.Errorf("a truncated page does not move on from %d", cursor)}
		}
		cursor = p.Cursor
		if err := ctx.Err(); err != nil {
			return cursor, err
		}
	}
}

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
// another spec are replaced. Run commands in one with StartExec, naming the
// request in WorkKey.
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

func execs(leaseID string) string { return "/leases/" + url.PathEscape(leaseID) + "/execs" }

// checkExec refuses a success answer that names no command.
func checkExec(op string, status int, e Exec) error {
	if e.ID == "" {
		return &Refused{Op: op, Status: status, Err: errors.New("the answer names no command")}
	}
	return nil
}
