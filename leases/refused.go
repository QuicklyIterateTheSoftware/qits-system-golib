package leases

import (
	"errors"
	"fmt"
	"strings"
)

// The refusal codes qits-system sends with the lease, work-volume and
// targets APIs. A refusal without one has Code "".
const (
	CodeLeaseExists      = "LEASE_EXISTS"        // 409: a live lease holds this owner ref or work key
	CodeLeaseEnding      = "LEASE_ENDING"        // 409: the spec of an ENDING or ENDED lease, or a claim of an ENDING one
	CodeLeaseNotRunning  = "LEASE_NOT_RUNNING"   // 409: a refresh of a lease that is not RUNNING, or a claim of an EXITED or FAILED one
	CodeWorkVolumeInUse  = "WORK_VOLUME_IN_USE"  // 409: a live lease uses the volume
	CodeNotATenant       = "NOT_A_TENANT"        // 403: the caller leases no slot type
	CodeSlotTypeNotYours = "SLOT_TYPE_NOT_YOURS" // 403: the caller leases another slot type
	CodeNotYourLease     = "NOT_YOUR_LEASE"      // 403: another owner's lease
	CodeImageNotAllowed  = "IMAGE_NOT_ALLOWED"   // 400: the image is not the slot type's
	CodeEnvKeyNotAllowed = "ENV_KEY_NOT_ALLOWED" // 400: an env key the runner sets itself

	CodeWorkVolumePurging          = "WORK_VOLUME_PURGING"           // 409: a hold of a volume marked for removal
	CodeNoReleaseTarget            = "NO_RELEASE_TARGET"             // 409: a hold while no target offers release memory
	CodeReleaseMemoryExceedsMemory = "RELEASE_MEMORY_EXCEEDS_MEMORY" // 400: an offer above the target's memory

	// qits-4385.
	CodeNoSuchLease      = "NO_SUCH_LEASE"       // 404: qits-system holds no such lease of the caller's
	CodeNoSuchWorkVolume = "NO_SUCH_WORK_VOLUME" // 404: qits-system holds no such work volume of the caller's

	// qits-3408.
	CodeNotAReleaseWorkKey = "NOT_A_RELEASE_WORK_KEY" // 400: a RELEASE work key that does not start with rel-
	CodeNotAReleaseLease   = "NOT_A_RELEASE_LEASE"    // 409: a step log page of a lease that is not RELEASE
	CodeTargetUnavailable  = "TARGET_UNAVAILABLE"     // 409: the lease's target's runner is not connected
	CodeDockerRefused      = "DOCKER_REFUSED"         // 403: the runner refused the docker request
	CodeDockerFailed       = "DOCKER_FAILED"          // 502: docker on the target failed
	CodeDockerTimeout      = "DOCKER_TIMEOUT"         // 504: the runner did not answer in time

	// qits-3545.
	CodeRepositoryNotInProject = "REPOSITORY_NOT_IN_PROJECT" // 403: the lease's repository is not of its own project

	// qits-3964.
	CodeReleaseTargetUnavailable = "RELEASE_TARGET_UNAVAILABLE" // 409: a hold that names a target that is unknown, not available or offers no release memory

	// qits-4171.
	CodeCapabilityUnsupported = "CAPABILITY_UNSUPPORTED" // 409: a hold that names a target reporting a required capability as not true
	CodeUnknownCapability     = "UNKNOWN_CAPABILITY"     // 400: a required capability qits-system does not know
	CodeReleaseTargetsBusy    = "RELEASE_TARGETS_BUSY"   // 409: every release target is full, or none reports the required capabilities; ask again later

	// qits-4754: ADHOC leases.
	CodeLeaseClaimed    = "LEASE_CLAIMED"      // 409: another installation claimed it; or a new spec for a claimed lease
	CodeLeaseNotClaimed = "LEASE_NOT_CLAIMED"  // 409: a report before the claim
	CodeLeaseEnded      = "LEASE_ENDED"        // 410: a claim or a report of a lease that is over; stop, or ask for a new one
	CodeLeaseIsAdhoc    = "LEASE_IS_ADHOC"     // 409: a refresh, a command or a log of an ADHOC lease, which no target runs
	CodeNotAnAdhocLease = "NOT_AN_ADHOC_LEASE" // 409: a claim or a report of a lease a target runs

	// qits-3510.
	CodeMountPolicyNotAllowed       = "MOUNT_POLICY_NOT_ALLOWED"      // 400: a mountPolicy on a lease that is not a RELEASE request's
	CodeReleaseIsolationUnsupported = "RELEASE_ISOLATION_UNSUPPORTED" // 409: a mountPolicy or secretFiles, and the target's runner does not report releaseIsolation

	// qits-4739.
	CodeProjectSessionsUnsupported = "PROJECT_SESSIONS_UNSUPPORTED" // 409: a spec.project, and the target's runner does not report projectSessions
	CodeProjectRequired            = "PROJECT_REQUIRED"             // 400: a new WORKSPACE or DESK spec without a spec.project
)

// The step log errors and the work key error, for errors.Is. A *Refused
// matches the one its code (or, for ErrNoStepLog, its 404 to the log page
// API) names; a *WorkKeyError matches ErrNotAReleaseWorkKey.
var (
	// ErrNotAReleaseWorkKey: a RELEASE work key that is not rel-<request>.
	// The client refuses one before it asks; qits-system refuses with
	// CodeNotAReleaseWorkKey.
	ErrNotAReleaseWorkKey = errors.New("leases: not a release work key")
	// ErrNotAReleaseLease: only a RELEASE lease has a step log (409).
	ErrNotAReleaseLease = errors.New("leases: not a release lease")
	// ErrTargetUnavailable: the lease's target's runner is not connected
	// (409). It can clear: ask again later.
	ErrTargetUnavailable = errors.New("leases: the lease's target is not connected")
	// ErrNoStepLog: qits-system holds no such lease of this service, the
	// lease is on no target yet (QUEUED), or its container is gone (404).
	ErrNoStepLog = errors.New("leases: no step log")
	// ErrDockerRefused: the runner refused the docker request, for example a
	// runner older than qits-3372 that has no log page (403).
	ErrDockerRefused = errors.New("leases: the runner refused the docker request")
)

// ReleaseWorkKeyPrefix starts every RELEASE work key: rel-<request>.
const ReleaseWorkKeyPrefix = "rel-"

// WorkKeyError is a work key the client refuses before it asks qits-system:
// a RELEASE work key must be rel-<request>, with something after rel-.
type WorkKeyError struct {
	WorkKey string
}

func (e *WorkKeyError) Error() string {
	return fmt.Sprintf("leases: %q is not a release work key: it must be %s<request>, such as %sqits-ci-rr-1",
		e.WorkKey, ReleaseWorkKeyPrefix, ReleaseWorkKeyPrefix)
}

// Is makes errors.Is(err, ErrNotAReleaseWorkKey) true.
func (e *WorkKeyError) Is(target error) bool { return target == ErrNotAReleaseWorkKey }

// CheckReleaseWorkKey refuses a work key that is not rel-<request>, as
// qits-system does: case counts, and "rel-" alone is refused. It returns a
// *WorkKeyError, or nil.
func CheckReleaseWorkKey(workKey string) error {
	if len(workKey) <= len(ReleaseWorkKeyPrefix) || !strings.HasPrefix(workKey, ReleaseWorkKeyPrefix) {
		return &WorkKeyError{WorkKey: workKey}
	}
	return nil
}

// Refused is every failure of a call: qits-system answered something other
// than success, or did not answer at all.
type Refused struct {
	// Op is what was asked, for the message: "create a lease".
	Op string
	// Status is qits-system's HTTP status; 0 when it did not answer.
	Status int
	// Code and Message are the refusal's error body; "" when it had none.
	Code    string
	Message string
	// Err is the transport error when Status is 0, or the decoding error of
	// a success answer that could not be read.
	Err error
	// logPage says the refusal answers the log page API, where 404 is ErrNoStepLog.
	logPage bool
}

func (r *Refused) Error() string {
	if r.Status == 0 {
		return fmt.Sprintf("leases: qits-system could not be asked to %s: %v", r.Op, r.Err)
	}
	msg := fmt.Sprintf("leases: qits-system answered %d", r.Status)
	if r.Code != "" {
		msg += " " + r.Code
	}
	msg += " when asked to " + r.Op
	if r.Message != "" {
		msg += ": " + r.Message
	}
	if r.Err != nil {
		msg += ": " + r.Err.Error()
	}
	return msg
}

func (r *Refused) Unwrap() error { return r.Err }

// Is matches the error a refusal's code names (ErrNotAReleaseWorkKey,
// ErrNotAReleaseLease, ErrTargetUnavailable, ErrDockerRefused), and
// ErrNoStepLog for a 404 of the log page API.
func (r *Refused) Is(target error) bool {
	switch target {
	case ErrNotAReleaseWorkKey:
		return r.Code == CodeNotAReleaseWorkKey
	case ErrNotAReleaseLease:
		return r.Code == CodeNotAReleaseLease
	case ErrTargetUnavailable:
		return r.Code == CodeTargetUnavailable
	case ErrDockerRefused:
		return r.Code == CodeDockerRefused
	case ErrNoStepLog:
		return r.logPage && r.Status == 404
	case ErrExecBusy:
		return r.Code == CodeExecBusy
	case ErrExecLimit:
		return r.Code == CodeExecLimit
	}
	return false
}

// Unreachable tells whether qits-system did not answer.
func (r *Refused) Unreachable() bool { return r.Status == 0 }

// Permanent tells whether asking again will not help: a 4xx other than 409.
// A 409 can clear when the other lease ends.
func (r *Refused) Permanent() bool { return r.Status >= 400 && r.Status < 500 && r.Status != 409 }

// AsRefused returns err as a *Refused, when it is one.
func AsRefused(err error) (*Refused, bool) {
	var r *Refused
	ok := errors.As(err, &r)
	return r, ok
}

// HasCode tells whether err is a refusal with code.
func HasCode(err error, code string) bool {
	r, ok := AsRefused(err)
	return ok && r.Code == code
}
