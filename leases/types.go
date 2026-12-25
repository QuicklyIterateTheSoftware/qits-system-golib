package leases

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// SlotType is the kind of work a lease runs. qits-system admits each
// application to one type only.
type SlotType string

// The slot types.
const (
	SlotWorkspace SlotType = "WORKSPACE"
	// SlotRelease is counted in MB of release memory, not slots: see
	// CreateLease.ReleaseMemory.
	SlotRelease SlotType = "RELEASE"
	// SlotImageBuild is a platform-owned BuildKit build lease counted in MB of
	// release memory (qits-3379).
	SlotImageBuild SlotType = "IMAGE_BUILD"
	// SlotAdhoc runs on a person's own machine (qits-4754): no target gets it
	// and no slot counts it. The person's CLI claims it (ClaimLease).
	SlotAdhoc SlotType = "ADHOC"
)

// MB is one unit of release memory: 1 MiB, docker's "m".
const MB = 1 << 20

// ReleaseMB is a RELEASE lease's release memory: n MB. 0 is a checkout or
// dependency step, which takes none and runs under a small fixed limit.
func ReleaseMB(n int) *int { return &n }

// LeaseState is a lease's life, as qits-system spells it.
type LeaseState string

// The lease states. QUEUED waits for a target; GRANTED has one; RUNNING runs
// its container; EXITED and FAILED stopped by themselves; ENDING was ended
// and waits for the runner; ENDED is gone for good.
const (
	StateQueued  LeaseState = "QUEUED"
	StateGranted LeaseState = "GRANTED"
	StateRunning LeaseState = "RUNNING"
	StateExited  LeaseState = "EXITED"
	StateFailed  LeaseState = "FAILED"
	StateEnding  LeaseState = "ENDING"
	StateEnded   LeaseState = "ENDED"
)

// Live tells whether the lease still holds its owner ref and work key:
// every state but ENDED. qits-system refuses a second live lease for them.
func (s LeaseState) Live() bool { return s != StateEnded }

// CreateLease is the body of the create API (qits-system's
// CreateLeaseRequest). The owner is never in the body: qits-system takes it
// from the caller's bearer. Empty fields are left out.
type CreateLease struct {
	SlotType SlotType `json:"slotType"`
	// OwnerRef is the owner's own key for the work: a row id, a run id.
	OwnerRef string `json:"ownerRef"`
	// ProjectID is the project's UUID; qits-system names its events by the project's slug.
	ProjectID string `json:"projectId,omitempty"`
	// WorkKey names the work volume, kept between leases: ws-<rowId>,
	// rel-<request>. A RELEASE lease must
	// have one, and it must start with rel- (CheckReleaseWorkKey).
	WorkKey string `json:"workKey,omitempty"`
	// Priority: higher first. Always sent, 0 by default.
	Priority int       `json:"priority"`
	Spec     LeaseSpec `json:"spec"`
	// PinTargetID limits placement to this target.
	PinTargetID string `json:"pinTargetId,omitempty"`
	// Adopt names a retired runner's container and volume to take over.
	Adopt *Adopt `json:"adopt,omitempty"`
	// AvoidTargetID: any other target first, this one only when no other can take it.
	AvoidTargetID string `json:"avoidTargetId,omitempty"`
	// ReleaseMemory is the MB a RELEASE lease takes from its target's
	// release memory (ReleaseMB). A RELEASE lease must send it, 0 included;
	// any other type must not. qits-system sets the container's memory
	// limit from it and ignores Spec.Limits.Memory.
	ReleaseMemory *int `json:"releaseMemory,omitempty"`
	// Repository is the repository a RELEASE lease is for (qits-3545). Its
	// ProjectID must be the lease's own; qits-system refuses any other type
	// (403 REPOSITORY_NOT_IN_PROJECT). The runner then mounts that
	// repository's objects from the node git mirror read-only at
	// /qits-node-git/<projectId>/<name>.git/objects, when the mirror holds it.
	Repository *LeaseRepository `json:"repository,omitempty"`
	// ImageBuild is the structured build specification of an IMAGE_BUILD lease (qits-3379).
	ImageBuild *ImageBuild `json:"imageBuild,omitempty"`
	// Requires are the capabilities the lease's target must report
	// (qits-2407); each is one of Capabilities. Empty is left out.
	Requires []string `json:"requires,omitempty"`
	// Holder is the person an ADHOC lease is for (qits-4754): the sub of their
	// token, not their user name. An ADHOC lease must name one; any other type
	// must not. Its Spec takes no MountPolicy, and its image must name the
	// platform's own registry.
	Holder string `json:"holder,omitempty"`
	// Reserved asks for the capacity a target reserves apart from its other
	// workspaces (qits-4851), which no other WORKSPACE lease may take. Only a
	// WORKSPACE lease may ask.
	Reserved bool `json:"reserved,omitempty"`
}

// Capabilities is the closed set of values CreateLease.Requires may hold.
var Capabilities = []string{"kvm"}

// ValidateRequires refuses a value outside Capabilities, or one named twice.
func ValidateRequires(req []string) error {
	seen := make(map[string]bool, len(req))
	for _, v := range req {
		if !slices.Contains(Capabilities, v) {
			return fmt.Errorf("unknown capability %q (known: %s)", v, strings.Join(Capabilities, ", "))
		}
		if seen[v] {
			return fmt.Errorf("duplicate capability %q in requires (known: %s)", v, strings.Join(Capabilities, ", "))
		}
		seen[v] = true
	}
	return nil
}

// ImageBuild is what a platform-owned IMAGE_BUILD lease builds (qits-3379).
type ImageBuild struct {
	Worktree      string            `json:"worktree,omitempty"`
	Context       string            `json:"context,omitempty"`
	DockerfileDir string            `json:"dockerfileDir,omitempty"`
	Dockerfile    string            `json:"dockerfile,omitempty"`
	Target        string            `json:"target,omitempty"`
	Image         string            `json:"image,omitempty"`
	Push          bool              `json:"push,omitempty"`
	OutputDir     string            `json:"outputDir,omitempty"`
	BuildArgs     map[string]string `json:"buildArgs,omitempty"`
	// Tags are further full image refs the same build pushes beside Image
	// (qits-3883): one build, one digest, several names. Push only.
	Tags []string `json:"tags,omitempty"`
	// CacheFrom is an image ref whose inline layer cache the build imports
	// (qits-3883); a ref that does not exist yet costs only the cache.
	CacheFrom string `json:"cacheFrom,omitempty"`
	// CacheInline exports the build's layer cache inline in the pushed image
	// (qits-3883): cache metadata in the image config, no extra blobs.
	CacheInline bool `json:"cacheInline,omitempty"`
}

// LeaseRepository names a repository: its project's UUID and its name there.
type LeaseRepository struct {
	ProjectID string `json:"projectId"`
	Name      string `json:"name"`
}

// Adopt is a retired runner's work to take over: its container and volume.
type Adopt struct {
	Container string `json:"container"`
	Volume    string `json:"volume"`
}

// LeaseSpec is what the runner starts: the image, its environment, the user
// and the limits. The environment carries secrets, so String never prints
// its values. In an answer every env value reads "<redacted>".
type LeaseSpec struct {
	Image  string            `json:"image"`
	Env    map[string]string `json:"env,omitempty"`
	User   string            `json:"user,omitempty"`
	Limits *Limits           `json:"limits,omitempty"`
	// MountPolicy is how the runner mounts the lease's work volume
	// (qits-3510): MountPolicyGitReadOnly or "". Only a RELEASE request's own
	// lease takes one (else 400 CodeMountPolicyNotAllowed), and only a runner
	// that reports releaseIsolation is sent one: the lease waits QUEUED until
	// its target's does, and a door that knows the target refuses with 409
	// CodeReleaseIsolationUnsupported. "" is left out of the body.
	MountPolicy string `json:"mountPolicy,omitempty"`
	// Project is the id of the project a WORKSPACE lease is for
	// (qits-4739): its container gets that project's session volume and does
	// not see other projects' session files. It is a letter or digit, then up
	// to 63 letters, digits, '_' or '-', because it becomes part of a docker
	// volume's name. Only a runner that reports projectSessions is sent one: the
	// lease waits QUEUED until a target's does, and a door that knows the target
	// refuses with 409 CodeProjectSessionsUnsupported. "" is left out of the body,
	// and qits-system refuses such a WORKSPACE spec with 400
	// CodeProjectRequired: the container would see every project's session files.
	Project string `json:"project,omitempty"`
}

// MountPolicyGitReadOnly mounts the request's git store, <workKey>/git,
// read-only at /workspace/git and /work/<workKey>/git (qits-3510).
const MountPolicyGitReadOnly = "GIT_READ_ONLY"

// String prints the spec without its env values.
func (s LeaseSpec) String() string {
	keys := make([]string, 0, len(s.Env))
	for k := range s.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	limits := "none"
	if s.Limits != nil {
		limits = fmt.Sprintf("%+v", *s.Limits)
	}
	mount := ""
	if s.MountPolicy != "" {
		mount = " mountPolicy=" + s.MountPolicy
	}
	project := ""
	if s.Project != "" {
		project = " project=" + s.Project
	}
	return fmt.Sprintf("LeaseSpec{image=%s env=%v user=%s limits=%s%s%s}", s.Image, keys, s.User, limits, mount, project)
}

// Limits are the container's limits. An unset limit is left out.
type Limits struct {
	Memory      string `json:"memory,omitempty"`
	MemorySwap  string `json:"memorySwap,omitempty"`
	PidsLimit   *int64 `json:"pidsLimit,omitempty"`
	CPUs        string `json:"cpus,omitempty"`
	OOMScoreAdj *int   `json:"oomScoreAdj,omitempty"`
}

// Lease is one lease as qits-system answers it (its Lease schema). Ids are
// UUID strings; an absent id or text is "".
//
// The names stand beside the ids (qits-4939). Each is also "" from a
// qits-system older than the names, and while it cannot read them, so an empty
// name never says that there is no project or target. A target can be renamed.
type Lease struct {
	ID       string   `json:"id"`
	SlotType SlotType `json:"slotType"`
	// Reserved is true on a WORKSPACE lease that asked for reserved capacity.
	Reserved bool   `json:"reserved,omitempty"`
	OwnerApp string `json:"ownerApp"`
	OwnerRef string `json:"ownerRef"`
	// ProjectID is the project's UUID.
	//
	// Deprecated: use ProjectSlug. A project is named by its slug (qits-4866);
	// qits-system will drop the UUID from its answer.
	ProjectID string `json:"projectId"`
	// ProjectSlug is the project's slug; "" for a lease of no project, and
	// while qits-projects does not tell qits-system the slug.
	ProjectSlug string `json:"projectSlug"`
	WorkKey     string `json:"workKey"`
	PinTargetID string `json:"pinTargetId"`
	// PinTargetName is the name of PinTargetID; "" when the lease is not
	// pinned or that target is gone.
	PinTargetName string `json:"pinTargetName"`
	AvoidTargetID string `json:"avoidTargetId"`
	TargetID      string `json:"targetId"`
	// TargetName is the name of TargetID; "" while the lease has no target
	// (QUEUED) or when that target is gone.
	TargetName string     `json:"targetName"`
	Priority   int        `json:"priority"`
	State      LeaseState `json:"state"`
	// Spec is the stored spec with every env value redacted; nil on an ADHOC
	// lease, whose spec only ClaimLease answers.
	Spec *LeaseSpec `json:"spec"`
	// SpecHash is qits-system's sha256 of the unredacted spec.
	SpecHash    string     `json:"specHash"`
	Adopt       *Adopt     `json:"adopt"`
	ExitCode    *int       `json:"exitCode"`
	Detail      string     `json:"detail"`
	RequestedAt time.Time  `json:"requestedAt"`
	GrantedAt   *time.Time `json:"grantedAt"`
	StartedAt   *time.Time `json:"startedAt"`
	EndedAt     *time.Time `json:"endedAt"`
	// OOMKills counts the lease's processes the OOM killer took; nil until a runner reported one.
	OOMKills *int64 `json:"oomKills"`
	// OOMScope is LEASE (its own limit) or NODE; "" when nothing was killed.
	OOMScope        string `json:"oomScope"`
	MemoryPeakBytes *int64 `json:"memoryPeakBytes"`
	// OOMKilled is docker's State.OOMKilled of the exited container: with
	// ExitCode it tells a step that failed from one the OOM killer stopped.
	// nil until a runner reported it.
	OOMKilled *bool `json:"oomKilled"`
	// Resolvers are the container's DNS servers; ResolversStale says the
	// node has one the container lacks, which RefreshLease fixes.
	Resolvers      []string `json:"resolvers"`
	ResolversStale bool     `json:"resolversStale"`
	// Generation counts refreshes; 0 is never refreshed.
	Generation int64 `json:"generation"`
	// ReleaseMemory is a RELEASE lease's MB; nil on any other type. Since
	// qits-3601 it is what the lease holds now.
	ReleaseMemory *int `json:"releaseMemory"`
	// ReleaseMemoryRequested is a growth of a RUNNING RELEASE lease that still
	// waits for room in its target's release memory (qits-3601); nil when
	// none. The lease keeps RUNNING with ReleaseMemory meanwhile.
	ReleaseMemoryRequested *int `json:"releaseMemoryRequested"`
	// MemoryLimitBytes is the container's memory limit as its runner last
	// applied and reported it (qits-3601); nil until a runner reported one.
	MemoryLimitBytes *int64 `json:"memoryLimitBytes"`
	// Role is RolePreparer for a target's standing release preparer; "" else.
	Role string `json:"role"`
	// Repository is the name of the repository a RELEASE lease is for, in
	// its own project (qits-3545); "" else.
	Repository string `json:"repository"`
	// ImageBuild is the build specification of an IMAGE_BUILD lease (qits-3379).
	ImageBuild *ImageBuild `json:"imageBuild,omitempty"`
	// Digest is the image digest built/pushed by an IMAGE_BUILD lease (qits-3379).
	Digest string `json:"digest,omitempty"`
	// Holder is the person an ADHOC lease is for, Host the machine that
	// claimed it (qits-4754); "" else, and Host also until it is claimed.
	Holder string `json:"holder,omitempty"`
	Host   string `json:"host,omitempty"`
}

// RolePreparer is the Role of a target's standing release preparer (qits-3601).
const RolePreparer = "PREPARER"

// ListFilter narrows ListLeases. Empty fields filter nothing. A qits:system
// caller always sees only its own leases; ENDED ones only when State asks.
type ListFilter struct {
	State    LeaseState
	SlotType SlotType
	TargetID string
}

// WorkVolume is a work volume as the hold and purge APIs answer it.
// PurgeRequestedAt is nil until it is marked for removal.
type WorkVolume struct {
	OwnerApp string `json:"ownerApp"`
	WorkKey  string `json:"workKey"`
	TargetID string `json:"targetId"`
	// TargetName is the name of TargetID, which a volume always has; "" when
	// that target is gone, when qits-system cannot read the names, or from one
	// older than the names (qits-4939).
	TargetName       string     `json:"targetName"`
	VolumeName       string     `json:"volumeName"`
	PurgeRequestedAt *time.Time `json:"purgeRequestedAt"`
}

// Target is one target as the targets API lists it, narrowed to what the
// lease owners read.
type Target struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// SlotsTotal is the slots placement grants against.
	SlotsTotal   int        `json:"slotsTotal"`
	Reservations SlotCounts `json:"reservations"`
	// Maximums per type; nil is no ceiling.
	Maximums MaybeSlotCounts `json:"maximums"`
	// Used are the GRANTED, RUNNING and ENDING leases per type.
	Used             SlotCounts `json:"used"`
	Login            *Login     `json:"login"`
	Connected        bool       `json:"connected"`
	ConnectedSince   *time.Time `json:"connectedSince"`
	Quarantined      bool       `json:"quarantined"`
	QuarantineReason string     `json:"quarantineReason"`
	QuarantinedAt    *time.Time `json:"quarantinedAt"`
	// Maintenance is the maintenance window that holds the target (qits-3705);
	// nil from a target view that has none. Active is false outside one.
	Maintenance   *TargetMaintenance `json:"maintenance"`
	RunnerVersion string             `json:"runnerVersion"`
	// Hostname and EngineID come from the runner's hello; "" before one.
	Hostname     string     `json:"hostname"`
	EngineID     string     `json:"engineId"`
	Registered   bool       `json:"registered"`
	RegisteredAt *time.Time `json:"registeredAt"`
	LastSeenAt   *time.Time `json:"lastSeenAt"`
	CreatedAt    *time.Time `json:"createdAt"`
	// ReleaseMemory is the release memory the target offers; nil when it
	// offers none.
	ReleaseMemory *ReleaseMemory `json:"releaseMemory"`
	// Capabilities is what the runner's hello reported (qits-2407), e.g.
	// {"kvm": true}; left out when none.
	Capabilities map[string]any `json:"capabilities,omitempty"`
}

// TargetMaintenance is what holds a target back for a person's work on it: it
// is granted nothing new while Active (qits-5207).
type TargetMaintenance struct {
	Active bool `json:"active"`
	// Kind is AD_HOC or SCHEDULED; "" when not active.
	Kind string `json:"kind"`
	// Reason is the window's, in the words of who set it; "" for none.
	Reason    string     `json:"reason"`
	StartedAt *time.Time `json:"startedAt"`
	// Until is when it ends, windows that follow one another without a gap
	// taken together; nil when a person ends it by hand, or when not active.
	Until     *time.Time `json:"until"`
	StartedBy string     `json:"startedBy"`
	// Leases is what the window does to running leases: DRAIN or END; "" when
	// not active.
	Leases string `json:"leases"`
}

// ReleaseMemory is a target's release memory in MB: what it offers, what its
// RELEASE leases take, and what is free; and the release requests it is
// given.
type ReleaseMemory struct {
	Total int `json:"total"`
	Used  int `json:"used"`
	Free  int `json:"free"`
	// RequestsAtOnce is how many release requests the target is given at
	// once (qits-4005): its release memory over a request's size, at most
	// its cores over release.cores-per-build, at least 1.
	RequestsAtOnce int `json:"requestsAtOnce"`
	// Provisioned is how many release requests it holds provisioned now
	// (qits-4019): the count RequestsAtOnce bounds.
	Provisioned int `json:"provisioned"`
	// RequestsFree is how many more release requests placement gives it now
	// (qits-4019), by the same check that admits one: a request moves only
	// to a target with one free (qits-4022). Never more than RequestsAtOnce
	// less Provisioned. 0 from a qits-system before qits-4019.
	RequestsFree int `json:"requestsFree"`
}

// SlotCounts are slots per pool: Desk is the reserved WORKSPACE leases' (CreateLease.Reserved),
// Workspace every other's.
type SlotCounts struct {
	Workspace int `json:"workspace"`
	Desk      int `json:"desk"`
}

// MaybeSlotCounts are slots per type where nil means none set.
type MaybeSlotCounts struct {
	Workspace *int `json:"workspace"`
	Desk      *int `json:"desk"`
}

// Login is a target's sign-in per harness: PRESENT, ABSENT or UNKNOWN, and
// when the runner last checked.
type Login struct {
	Claude string `json:"claude"`
	Kimi   string `json:"kimi"`
	// Agy is the Antigravity CLI's sign-in; a qits-system that predates it
	// leaves it out, and a reader treats that "" as UNKNOWN.
	Agy       string     `json:"agy"`
	CheckedAt *time.Time `json:"checkedAt"`
}

// Capacity is how many more leases of one type the targets can grant now
// (qits-system's TargetCapacity). For RELEASE the figures are MB of release
// memory, not leases.
type Capacity struct {
	SlotType SlotType `json:"slotType"`
	// Held are the type's GRANTED, RUNNING and ENDING leases.
	Held int `json:"held"`
	// Queued are its QUEUED leases.
	Queued int `json:"queued"`
	// Grantable is the sum of Targets[].Grantable.
	Grantable int              `json:"grantable"`
	Targets   []TargetCapacity `json:"targets"`
}

// TargetCapacity is one target's part of Capacity.
type TargetCapacity struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Held      int    `json:"held"`
	Grantable int    `json:"grantable"`
	// Detail says why the target grants no more; "" when it does.
	Detail string `json:"detail"`
}

// errorBody is qits-system's refusal: {"code": …, "message": …}.
type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// readRefusal reads an error body, leniently: a body that is no error body
// gives empty fields.
func readRefusal(raw []byte) errorBody {
	var b errorBody
	if len(strings.TrimSpace(string(raw))) == 0 || json.Unmarshal(raw, &b) != nil {
		return errorBody{}
	}
	return b
}
