// Package leases is the Go client for qits-system's lease APIs: leases, work
// volumes and targets. A service asks for a slot of its type, follows the
// lease, refreshes or rolls it, and ends it. qits-system names the lease's
// owner from the caller's bearer, never from the body.
//
// Every failure is a *Refused. A read or an end of a lease qits-system does
// not hold, and a purge of a work volume it does not hold, is no failure: the
// call answers found = false. Only a 404 that names the thing as missing says
// so; any other 404 is a *Refused (isMissing).
package leases

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"unicode/utf16"

	"qits.wohlben.eu/qits-integrations-golib/httpx"
)

// ReasonMax is the longest reason the end API takes, in UTF-16 units as
// qits-system counts them. EndLease cuts a longer one.
const ReasonMax = 500

// maxAnswer bounds what a call reads of an answer.
const maxAnswer = 32 << 20

// Options configure a Client.
type Options struct {
	// URL is qits-system's origin: scheme, host and port, no path.
	// QITS_SYSTEM_URL when empty, else https://system.qits.$QITS_DOMAIN.
	URL string
	// Tokens gives the service's own qits:system bearer (auth.FromEnv).
	// Used only when Client is nil.
	Tokens httpx.TokenSource
	// Client sends the requests. httpx.NewClient(Tokens) when nil: the
	// platform headers, and the bearer on platform hosts.
	Client *http.Client
}

// Client calls qits-system's lease APIs. It is safe for concurrent use.
type Client struct {
	base string
	http *http.Client
}

// New returns a client for the qits-system at opts.URL.
func New(opts Options) (*Client, error) {
	base, err := origin(opts.URL)
	if err != nil {
		return nil, err
	}
	c := opts.Client
	if c == nil {
		c = httpx.NewClient(opts.Tokens)
	}
	return &Client{base: base + "/system/api", http: c}, nil
}

// origin is raw (or the default address) as a bare origin, with no trailing slash.
func origin(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv("QITS_SYSTEM_URL"))
	}
	if raw == "" {
		domain := strings.TrimSpace(os.Getenv("QITS_DOMAIN"))
		if domain == "" {
			return "", errors.New("leases: no qits-system address: set Options.URL, QITS_SYSTEM_URL or QITS_DOMAIN")
		}
		raw = "https://system.qits." + domain
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return "", fmt.Errorf("leases: qits-system's address %q is not an origin (scheme, host and port, no path)", raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

// CreateLease asks for a slot (POST /leases). The lease is QUEUED until
// qits-system grants it a target. A live lease for the same owner ref is
// refused with CodeLeaseExists. A RELEASE lease whose work key is not
// rel-<request> is refused before the call, with a *WorkKeyError
// (ErrNotAReleaseWorkKey).
func (c *Client) CreateLease(ctx context.Context, req CreateLease) (Lease, error) {
	const op = "create a lease"
	if req.SlotType == SlotRelease || req.SlotType == SlotImageBuild {
		if err := CheckReleaseWorkKey(req.WorkKey); err != nil {
			return Lease{}, err
		}
	}
	if err := ValidateRequires(req.Requires); err != nil {
		return Lease{}, err
	}
	var l Lease
	status, err := c.do(ctx, op, http.MethodPost, "/leases", nil, req, &l, http.StatusCreated, http.StatusOK)
	if err != nil {
		return Lease{}, err
	}
	return l, checkLease(op, status, l)
}

// ListLeases lists this service's leases, oldest first (GET /leases).
func (c *Client) ListLeases(ctx context.Context, f ListFilter) ([]Lease, error) {
	q := url.Values{}
	if f.State != "" {
		q.Set("state", string(f.State))
	}
	if f.SlotType != "" {
		q.Set("slotType", string(f.SlotType))
	}
	if f.TargetID != "" {
		q.Set("targetId", f.TargetID)
	}
	const op = "list the leases"
	var list []Lease
	status, err := c.do(ctx, op, http.MethodGet, "/leases", q, nil, &list, http.StatusOK)
	if err != nil {
		return nil, err
	}
	if list == nil {
		return nil, &Refused{Op: op, Status: status, Err: errors.New("the answer is no list")}
	}
	return list, nil
}

// GetLease reads one lease (GET /leases/{id}). found is false when
// qits-system holds no such lease of this service.
func (c *Client) GetLease(ctx context.Context, id string) (l Lease, found bool, err error) {
	return c.optionalLease(ctx, "read lease "+id, http.MethodGet, id, nil)
}

// EndLease ends a lease (DELETE /leases/{id}): ENDING until the runner
// reports it gone, or ENDED at once. reason, when not empty, lands in the
// lease's detail; it is cut to ReasonMax. found is false when qits-system
// holds no such lease, which is the outcome that was asked for.
func (c *Client) EndLease(ctx context.Context, id, reason string) (l Lease, found bool, err error) {
	var q url.Values
	if reason != "" {
		q = url.Values{"reason": {CutReason(reason)}}
	}
	return c.optionalLease(ctx, "end lease "+id, http.MethodDelete, id, q)
}

// RefreshLease raises a RUNNING lease's generation (POST
// /leases/{id}/refresh): the runner recreates its container and keeps its
// work volume. A lease that is not RUNNING is refused with CodeLeaseNotRunning.
func (c *Client) RefreshLease(ctx context.Context, id string) (Lease, error) {
	op := "refresh lease " + id
	var l Lease
	status, err := c.do(ctx, op, http.MethodPost, "/leases/"+url.PathEscape(id)+"/refresh", nil, nil, &l, http.StatusOK)
	if err != nil {
		return Lease{}, err
	}
	return l, checkLease(op, status, l)
}

// ReplaceLeaseSpec rolls a lease to a new spec (PUT /leases/{id}/spec): the
// runner recreates its container. An ENDING or ENDED lease is refused with
// CodeLeaseEnding.
func (c *Client) ReplaceLeaseSpec(ctx context.Context, id string, spec LeaseSpec) (Lease, error) {
	op := "roll lease " + id
	body := struct {
		Spec LeaseSpec `json:"spec"`
	}{spec}
	var l Lease
	status, err := c.do(ctx, op, http.MethodPut, "/leases/"+url.PathEscape(id)+"/spec", nil, body, &l, http.StatusOK)
	if err != nil {
		return Lease{}, err
	}
	return l, checkLease(op, status, l)
}

// HoldWorkVolume holds this service's work volume with no lease (PUT
// /work-volumes/{workKey}): a release request's volume for its whole life.
// qits-system places it on a target that offers release memory; every
// RELEASE lease of that work key then runs there. created is false when the
// volume was already held. Only a RELEASE tenant may hold one. A volume
// marked for removal is refused with CodeWorkVolumePurging; no target that
// offers release memory, with CodeNoReleaseTarget. PurgeWorkVolume removes it.
// The work key must be rel-<request>: another is refused before the call,
// with a *WorkKeyError (ErrNotAReleaseWorkKey).
func (c *Client) HoldWorkVolume(ctx context.Context, workKey string) (v WorkVolume, created bool, err error) {
	return c.HoldWorkVolumeOn(ctx, workKey, "")
}

// HoldWorkVolumeOn is HoldWorkVolume that puts a new volume on targetID
// (?targetId=, qits-3964): the owner moves its work to a target with room.
// "" places it as HoldWorkVolume does. An existing volume is answered where
// it is, so compare its TargetID. A target that is unknown, not available,
// offers no release memory or holds as many requests as it builds at once
// (qits-4022) is refused with CodeReleaseTargetUnavailable.
func (c *Client) HoldWorkVolumeOn(ctx context.Context, workKey, targetID string) (v WorkVolume, created bool, err error) {
	return c.holdWorkVolume(ctx, workKey, targetID, false, nil)
}

// HoldWorkVolumeRequiring is HoldWorkVolume for a request whose leases need
// capabilities (?requires=, qits-4171): a new volume goes only on a target
// that reports every one. requires holds values of Capabilities; another, or
// one named twice, is refused before the call. Empty sends nothing, as
// HoldWorkVolume. No connected target that reports them is CodeReleaseTargetsBusy,
// the waiting reason in the Message ("Waits for a target with kvm ...").
func (c *Client) HoldWorkVolumeRequiring(ctx context.Context, workKey string, requires []string) (v WorkVolume, created bool, err error) {
	return c.HoldWorkVolumeOnRequiring(ctx, workKey, "", requires)
}

// HoldWorkVolumeOnRequiring is HoldWorkVolumeOn with requires, as
// HoldWorkVolumeRequiring. A named target that reports a required capability
// as not true is refused with CodeCapabilityUnsupported.
func (c *Client) HoldWorkVolumeOnRequiring(ctx context.Context, workKey, targetID string, requires []string) (v WorkVolume, created bool, err error) {
	return c.holdWorkVolume(ctx, workKey, targetID, false, requires)
}

// ForceWorkVolumeOnRequiring is ForceWorkVolumeOn with requires, as
// HoldWorkVolumeRequiring.
func (c *Client) ForceWorkVolumeOnRequiring(ctx context.Context, workKey, targetID string, requires []string) (v WorkVolume, created bool, err error) {
	if targetID == "" {
		return WorkVolume{}, false, errors.New("leases: a forced hold names its target")
	}
	return c.holdWorkVolume(ctx, workKey, targetID, true, requires)
}

// ForceWorkVolumeOn is HoldWorkVolumeOn (&force=true, qits-4022) that puts
// a new volume on targetID even when that target holds as many requests as
// it builds at once: a person moves a request there by name. A target that
// is unknown, not available or offers no release memory is still refused.
func (c *Client) ForceWorkVolumeOn(ctx context.Context, workKey, targetID string) (v WorkVolume, created bool, err error) {
	if targetID == "" {
		return WorkVolume{}, false, errors.New("leases: a forced hold names its target")
	}
	return c.holdWorkVolume(ctx, workKey, targetID, true, nil)
}

func (c *Client) holdWorkVolume(ctx context.Context, workKey, targetID string, force bool, requires []string) (v WorkVolume, created bool, err error) {
	op := "hold work volume " + workKey
	if err := CheckReleaseWorkKey(workKey); err != nil {
		return WorkVolume{}, false, err
	}
	if err := ValidateRequires(requires); err != nil {
		return WorkVolume{}, false, err
	}
	q := url.Values{}
	if targetID != "" {
		op += " on target " + targetID
		q.Set("targetId", targetID)
		if force {
			op += " by force"
			q.Set("force", "true")
		}
	}
	if len(requires) > 0 {
		op += " requiring " + strings.Join(requires, ",")
		q["requires"] = requires
	}
	status, err := c.do(ctx, op, http.MethodPut, "/work-volumes/"+url.PathEscape(workKey), q, nil, &v, http.StatusCreated, http.StatusOK)
	if err != nil {
		return WorkVolume{}, false, err
	}
	if v.WorkKey == "" {
		return WorkVolume{}, false, &Refused{Op: op, Status: status, Err: errors.New("the answer names no work volume")}
	}
	return v, status == http.StatusCreated, nil
}

// PurgeWorkVolume marks this service's work volume for removal (DELETE
// /work-volumes/{workKey}); the runner removes it. found is false when
// qits-system holds no such volume. A volume a live lease uses is refused
// with CodeWorkVolumeInUse. An answer without a body gives an empty WorkVolume.
func (c *Client) PurgeWorkVolume(ctx context.Context, workKey string) (v WorkVolume, found bool, err error) {
	op := "purge work volume " + workKey
	_, err = c.do(ctx, op, http.MethodDelete, "/work-volumes/"+url.PathEscape(workKey), nil, nil, &v, http.StatusAccepted, http.StatusOK)
	if isMissing(err, CodeNoSuchWorkVolume, "No work volume "+workKey) {
		return WorkVolume{}, false, nil
	}
	if err != nil {
		return WorkVolume{}, false, err
	}
	return v, true, nil
}

// ListTargets lists the targets (GET /targets).
func (c *Client) ListTargets(ctx context.Context) ([]Target, error) {
	const op = "list the targets"
	var list []Target
	status, err := c.do(ctx, op, http.MethodGet, "/targets", nil, nil, &list, http.StatusOK)
	if err != nil {
		return nil, err
	}
	if list == nil {
		return nil, &Refused{Op: op, Status: status, Err: errors.New("the answer is no list")}
	}
	return list, nil
}

// TargetCapacity reads how many more leases of slot the targets can grant
// now (GET /targets/capacity).
func (c *Client) TargetCapacity(ctx context.Context, slot SlotType) (Capacity, error) {
	op := "read the " + string(slot) + " capacity"
	var capacity Capacity
	_, err := c.do(ctx, op, http.MethodGet, "/targets/capacity", url.Values{"slotType": {string(slot)}}, nil, &capacity, http.StatusOK)
	if err != nil {
		return Capacity{}, err
	}
	return capacity, nil
}

// CutReason cuts reason to ReasonMax UTF-16 units, at a character boundary.
func CutReason(reason string) string {
	units := 0
	for i, r := range reason {
		n := utf16.RuneLen(r)
		if units+n > ReasonMax {
			return reason[:i]
		}
		units += n
	}
	return reason
}

func (c *Client) optionalLease(ctx context.Context, op, method, id string, q url.Values) (Lease, bool, error) {
	var l Lease
	status, err := c.do(ctx, op, method, "/leases/"+url.PathEscape(id), q, nil, &l, http.StatusOK)
	if isMissing(err, CodeNoSuchLease, "No lease "+id) {
		return Lease{}, false, nil
	}
	if err != nil {
		return Lease{}, false, err
	}
	return l, true, checkLease(op, status, l)
}

// checkLease refuses a success answer that names no lease.
func checkLease(op string, status int, l Lease) error {
	if l.ID == "" {
		return &Refused{Op: op, Status: status, Err: errors.New("the answer names no lease")}
	}
	return nil
}

// isMissing tells whether err is the 404 that names the thing asked for as
// missing: by code, or, when the answer has no code (a qits-system before
// qits-4385), by its exact sentence. Callers end what they hold on it, so a
// 404 for any other reason (a wrong path, a proxy) is not one.
func isMissing(err error, code, sentence string) bool {
	r, ok := AsRefused(err)
	return ok && r.Status == http.StatusNotFound && (r.Code == code || r.Code == "" && r.Message == sentence)
}

// isNotFound tells whether err is any 404. It is for the APIs whose 404 has
// no code of its own yet (GetExec, SetLeasePriority); see isMissing.
func isNotFound(err error) bool {
	r, ok := AsRefused(err)
	return ok && r.Status == http.StatusNotFound
}

// do sends one request and decodes a success answer into out. An empty
// success body leaves out as it is. Any other status is a *Refused.
func (c *Client) do(ctx context.Context, op, method, path string, q url.Values, in, out any, ok ...int) (int, error) {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return 0, fmt.Errorf("leases: the request to %s cannot be written: %w", op, err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return 0, fmt.Errorf("leases: the request to %s cannot be built: %w", op, err)
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, &Refused{Op: op, Err: err}
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	if err != nil {
		return res.StatusCode, &Refused{Op: op, Status: res.StatusCode, Err: fmt.Errorf("reading the answer: %w", err)}
	}
	if len(raw) > maxAnswer {
		// Cut off, it reads as "unexpected end of JSON input" (qits-3545): say what it is.
		return res.StatusCode, &Refused{Op: op, Status: res.StatusCode, Err: fmt.Errorf("the answer is larger than %d MiB, the most a call reads", maxAnswer>>20)}
	}
	for _, s := range ok {
		if res.StatusCode == s {
			if len(bytes.TrimSpace(raw)) == 0 {
				return res.StatusCode, nil
			}
			if err := json.Unmarshal(raw, out); err != nil {
				return res.StatusCode, &Refused{Op: op, Status: res.StatusCode, Err: fmt.Errorf("the answer is not readable: %w", err)}
			}
			return res.StatusCode, nil
		}
	}
	b := readRefusal(raw)
	return res.StatusCode, &Refused{Op: op, Status: res.StatusCode, Code: b.Code, Message: b.Message}
}
