package leases

import (
	"errors"
	"fmt"
)

// The refusal codes qits-system sends with the lease, work-volume and
// targets APIs. A refusal without one has Code "".
const (
	CodeLeaseExists      = "LEASE_EXISTS"        // 409: a live lease holds this owner ref or work key
	CodeLeaseEnding      = "LEASE_ENDING"        // 409: the spec of an ENDING or ENDED lease
	CodeLeaseNotRunning  = "LEASE_NOT_RUNNING"   // 409: a refresh of a lease that is not RUNNING
	CodeWorkVolumeInUse  = "WORK_VOLUME_IN_USE"  // 409: a live lease uses the volume
	CodeNotATenant       = "NOT_A_TENANT"        // 403: the caller leases no slot type
	CodeSlotTypeNotYours = "SLOT_TYPE_NOT_YOURS" // 403: the caller leases another slot type
	CodeNotYourLease     = "NOT_YOUR_LEASE"      // 403: another owner's lease
	CodeImageNotAllowed  = "IMAGE_NOT_ALLOWED"   // 400: the image is not the slot type's
	CodeEnvKeyNotAllowed = "ENV_KEY_NOT_ALLOWED" // 400: an env key the runner sets itself

	CodeWorkVolumePurging          = "WORK_VOLUME_PURGING"           // 409: a hold of a volume marked for removal
	CodeNoReleaseTarget            = "NO_RELEASE_TARGET"             // 409: a hold while no target offers release memory
	CodeReleaseMemoryExceedsMemory = "RELEASE_MEMORY_EXCEEDS_MEMORY" // 400: an offer above the target's memory
)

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
