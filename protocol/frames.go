package protocol

import (
	"fmt"
	"slices"
)

// Frame is one control-socket message, in either direction.
type Frame interface {
	// FrameType is the frame's "type" discriminator.
	FrameType() string
}

// Ptr is a pointer to v: the nullable fields' constructor.
func Ptr[T any](v T) *T { return &v }

// --- lifecycle, runner -> host ---------------------------------------------------------------

// Hello is the first frame a runner sends: which binary it is, which protocol it
// speaks, how many slots its operator configured and what its host can do.
// HeldLeases is written only when non-empty.
type Hello struct {
	RunnerVersion     *string
	CapabilityVersion int
	Slots             int
	Capabilities      *Capabilities
	HeldLeases        []string
}

// Capabilities is a Hello's capabilities: the base's docker, arch and os, an
// always-empty labels object (the target runner sends none; decoding checks it
// is an object and drops it), then the target runner's keys, each always written
// except renewsSignIn and sharedBuilder, which are written only when true.
// An absent key reads as false, 0 or nil.
type Capabilities struct {
	Docker           bool
	Arch             *string
	OS               *string
	Slots            int
	EngineID         *string
	Hostname         *string
	CredentialVolume *string
	Buildkit         bool
	ReleaseIsolation bool
	// ProjectSessions says the runner honours a LeaseSpec's Project (qits-4739).
	// Absent reads as false.
	ProjectSessions bool
	KVM             bool
	// PullsBeforeDrain says the runner pulls its new image while it still
	// serves, drains only after the pull succeeds and says so with
	// UpgradeReady; qits-system keeps such a runner serving until then
	// (qits-4786). Absent reads as false.
	PullsBeforeDrain bool
	// RenewsSignIn says the runner honours a SignIn's Renew (qits-4997).
	// Absent reads as false.
	RenewsSignIn bool
	// SharedBuilder says the runner answers a SharedImageBuild frame: its node
	// has the shared image builder (qits-5338). Absent reads as false.
	SharedBuilder bool
}

// Reserve asks for work. Unused by the target runner: the server allocates.
type Reserve struct{}

// Heartbeat keeps the socket alive, in both directions.
type Heartbeat struct{}

// UpgradeReady says "I pulled this version and now drain; stop giving me work"
// (qits-4786). Version is always written, null when nil.
type UpgradeReady struct{ Version *string }

func (Hello) FrameType() string        { return TypeHello }
func (Reserve) FrameType() string      { return TypeReserve }
func (Heartbeat) FrameType() string    { return TypeHeartbeat }
func (UpgradeReady) FrameType() string { return TypeUpgradeReady }

// --- lifecycle, host -> runner ---------------------------------------------------------------

// Ack answers a Hello (and is re-sent whenever the target's cap changes):
// capabilityVersion, slots, then the target runner's extensions in
// SystemRunnerAck's order, then adoptedLeases when non-nil (nil, absent, says
// nothing about held leases; empty adopts none).
type Ack struct {
	CapabilityVersion int
	Slots             int
	// SlotImages is always written: {"workspace"} and "release" when non-nil. A host
	// may still send "desk", for the runners that know the DESK type; it is not read (qits-4856).
	SlotImages SlotImages
	// ProbeImage is always written, null when nil.
	ProbeImage *string
	// RegistryMirrors is always written: null when nil, which is not an empty map.
	RegistryMirrors map[string]string
	// NodeMirror is left out when nil, which a runner reads as off.
	NodeMirror *NodeMirror
	// NodeMirrorResets is left out when nil: no reset was ever asked.
	NodeMirrorResets *NodeMirrorResets
	// BuilderMemory is the builder's budget in MB, left out when nil or not positive.
	BuilderMemory *int
	AdoptedLeases []string
}

// SlotImages is the image prefix each slot type's lease image must start with.
// IMAGE_BUILD uses Release's.
type SlotImages struct {
	Workspace *string
	// Release is left out when nil.
	Release *string
}

// Of is slot type t's prefix, or nil.
func (s SlotImages) Of(t SlotType) *string {
	switch t {
	case SlotWorkspace:
		return s.Workspace
	case SlotRelease, SlotImageBuild:
		return s.Release
	}
	return nil
}

// NodeMirror is the node mirror the host wants on the target. All off is
// {"git": false} alone, and a decoded off is always the zero NodeMirror
// whatever else the object held. Artifacts, Images and the four optional urls
// are written only when true or non-nil; the other strings always, null when nil.
type NodeMirror struct {
	Git            bool
	Artifacts      bool
	Images         bool
	Image          *string
	ClientID       *string
	ClientSecret   *string
	TokenURL       *string
	GithostURL     *string
	EventsURL      *string
	ProjectsURL    *string
	RegistryURL    *string
	MirrorURL      *string
	ImageMirrorURL *string
	GoModulePrefix *string
}

// Any reports whether the mirror runs at all.
func (m NodeMirror) Any() bool { return m.Git || m.Artifacts || m.Images }

// String never prints the client secret.
func (m NodeMirror) String() string {
	secret := "<nil>"
	if m.ClientSecret != nil {
		secret = "***"
	}
	return fmt.Sprintf("NodeMirror{git=%t artifacts=%t images=%t image=%s clientId=%s clientSecret=%s}",
		m.Git, m.Artifacts, m.Images, deref(m.Image), deref(m.ClientID), secret)
}

// NodeMirrorResets is each node mirror option's reset generation. Git is
// always written; Artifacts and Images only above 0. None may be negative.
type NodeMirrorResets struct {
	Git       int64
	Artifacts int64
	Images    int64
}

// Backlog tells a runner how much work is queued. Unused by the target runner.
type Backlog struct{ Queued int }

// Nothing answers a Reserve with no work.
type Nothing struct{}

// Upgrade tells a runner to become the pinned version. Each field is always
// written, null when nil. FROZEN: the type and its three string fields are how
// an installed runner of any older version is told to become the current one,
// so none may be renamed, retyped or removed (as the Java runner's Upgrade
// recorded); a field may only be added.
type Upgrade struct {
	Version *string
	Image   *string
	SHA256  *string
}

// Retire ends a runner's connection for good. Kind is written only when it is
// DELETED; the zero value is SUPERSEDED.
type Retire struct {
	Reason *string
	Kind   RetireKind
}

// Quarantined tells a runner it gets no work until further notice.
type Quarantined struct {
	Reason *string
	// Since is an ISO-8601 instant.
	Since *string
}

// Reinstated lifts a quarantine. By is "admin" or "healthcheck".
type Reinstated struct{ By *string }

func (Ack) FrameType() string         { return TypeAck }
func (Backlog) FrameType() string     { return TypeBacklog }
func (Nothing) FrameType() string     { return TypeNothing }
func (Upgrade) FrameType() string     { return TypeUpgrade }
func (Retire) FrameType() string      { return TypeRetire }
func (Quarantined) FrameType() string { return TypeQuarantined }
func (Reinstated) FrameType() string  { return TypeReinstated }

// --- target frames, qits-system -> runner ----------------------------------------------------

// Estate is the whole desired state of a target. Leases is required (absent is
// malformed, never empty); Purges, WarmImages and WorkVolumes are always
// written ([] when nil) and absent reads as empty. HostCleanup (OWN or NODE)
// is left out while nil. A lease of a removed slot type (CI, AGENT) is dropped
// on decode.
type Estate struct {
	Leases      []LeaseEntry
	Purges      []string
	WarmImages  []string
	WorkVolumes []string
	HostCleanup *string
}

// LeaseEntry is one lease qits-system placed on the target. LeaseID, SlotType
// and Desired are required; a RUNNING entry also needs Spec and a non-blank
// SpecHash. Written in this order: leaseId, slotType, desired, spec, specHash,
// workVolume, adopt (each null when nil), then generation (when not 0), memory
// and role (when not blank), repository and imageBuild (when non-nil) and
// memoryGeneration (when not 0).
type LeaseEntry struct {
	LeaseID          string
	SlotType         SlotType
	Desired          DesiredState
	Spec             *LeaseSpec
	SpecHash         *string
	WorkVolume       *string
	Adopt            *Adopt
	Generation       int64
	Memory           *string
	Role             *string
	Repository       *LeaseRepository
	ImageBuild       *ImageBuild
	MemoryGeneration int64
}

// Preparer reports whether this entry is a target's standing release preparer.
func (e LeaseEntry) Preparer() bool { return e.Role != nil && *e.Role == RolePreparer }

// Adopt names a retired runner's container and volume a lease takes over.
type Adopt struct {
	Container *string
	Volume    *string
}

// LeaseRepository is the repository whose mirrored objects a release lease
// mounts (qits-3545). On decode one this version cannot read is read as none.
type LeaseRepository struct {
	ProjectID string
	Name      string
}

// ObjectsSubpath is the repository's object store below the node git mirror.
func (r LeaseRepository) ObjectsSubpath() string { return r.ProjectID + "/" + r.Name + ".git/objects" }

// ObjectsPath is where a release container sees that object store.
func (r LeaseRepository) ObjectsPath() string { return NodeGitDir + "/" + r.ObjectsSubpath() }

// LeaseSpec is what a lease's container runs. Image is required; env, user and
// limits are always written, mountPolicy and project only when non-nil, requires
// only when non-empty.
type LeaseSpec struct {
	Image       string
	Env         map[string]string
	User        *string
	Limits      Limits
	MountPolicy *MountPolicy
	Requires    []string
	// Project is the id of the project a WORKSPACE lease is for
	// (qits-4739): the runner mounts that project's session volume, so the
	// container does not see other projects' session files. A blank or malformed
	// one is refused, both ways. Send it only to a runner whose Hello says
	// ProjectSessions: any other ignores it and shows the shared files.
	Project *string
}

// String prints the env's keys only: its values hold tokens.
func (s LeaseSpec) String() string {
	return fmt.Sprintf("LeaseSpec{image=%s env=%v user=%s}", s.Image, sortedKeys(s.Env), deref(s.User))
}

// Limits is a spec's resource limits; every field is always written, null when nil.
type Limits struct {
	Memory      *string
	MemorySwap  *string
	PidsLimit   *int64
	CPUs        *string
	OOMScoreAdj *int
}

// ImageBuild is an IMAGE_BUILD lease's structured spec (qits-3379). Every
// field is left out while nil, false or empty. The strings are trimmed and
// checked as the Java record checks them; push needs an image and no
// outputDir, and tags need push.
type ImageBuild struct {
	Worktree      *string
	Context       *string
	DockerfileDir *string
	Dockerfile    *string
	Target        *string
	Image         *string
	Push          bool
	OutputDir     *string
	BuildArgs     map[string]string
	Tags          []string
	CacheFrom     *string
	CacheInline   bool
}

// ProbeLogin asks for the target's login state.
type ProbeLogin struct{}

// HealthCheck asks for a health report; RequestID is left out while nil.
type HealthCheck struct{ RequestID *string }

// SignIn starts a harness sign-in. Renew asks to sign in again although a login
// is present (qits-4997); it is written only when true.
type SignIn struct {
	SignInID string
	Harness  string
	Renew    bool
}

// SignInCode hands a sign-in its code. String never prints the code.
type SignInCode struct {
	SignInID string
	Code     string
}

func (c SignInCode) String() string {
	return "SignInCode{signInId=" + c.SignInID + ", code=<redacted>}"
}

// SignInCancel cancels a sign-in.
type SignInCancel struct{ SignInID string }

// Docker asks the runner to run one docker operation on the target's own
// resources, or one of the three host cleanups. RequestID is a UUID, written
// in its canonical lowercase form. Every field is always written, null when
// nil, except GC, which is left out while nil.
type Docker struct {
	RequestID      string
	Op             DockerOp
	Name           *string
	Tail           *int
	Since          *string
	Argv           []string
	TimeoutSeconds *int
	// GC is the cleanup ops' request, a JSON object as a string:
	// {"dryRun", "minAge", "keep", "keepPrefixes"} for GC_IMAGES,
	// {"dryRun", "minAge"} for GC_VOLUMES,
	// {"dryRun", "keepStorageBytes", "builderKeepStorageBytes"} for GC_BUILD_CACHE.
	GC *string
}

// Exec runs, reads or ends a command in a running lease (qits-3601). ExecID is
// required unless Op is STATES; START needs a non-empty Argv; Offset is not
// negative. ExecIDs is written null when empty, SecretFiles only when true; a
// blank WorkVolume is nil.
type Exec struct {
	RequestID   string
	Op          ExecOp
	LeaseID     string
	ExecID      *string
	Argv        []string
	Env         map[string]string
	Workdir     *string
	Offset      *int64
	WorkVolume  *string
	SecretEnv   *bool
	ExecIDs     []string
	SecretFiles bool
}

// String prints the env's keys only.
func (e Exec) String() string {
	return fmt.Sprintf("Exec{requestId=%s op=%s leaseId=%s execId=%s argv=%v env=%v}",
		e.RequestID, e.Op, e.LeaseID, deref(e.ExecID), e.Argv, sortedKeys(e.Env))
}

// SharedImageBuild begins or ends an image build inside a running RELEASE lease
// on the node's shared builder (type "image-build", qits-5338). It is not the
// ImageBuild of an IMAGE_BUILD lease's spec. LeaseID and BuildID are required,
// and BEGIN needs an Image; END carries none and is written with null.
type SharedImageBuild struct {
	RequestID string
	Op        ImageBuildOp
	LeaseID   string
	BuildID   string
	Image     *string
}

func (Estate) FrameType() string           { return TypeEstate }
func (ProbeLogin) FrameType() string       { return TypeProbeLogin }
func (HealthCheck) FrameType() string      { return TypeHealthCheck }
func (SignIn) FrameType() string           { return TypeSignIn }
func (SignInCode) FrameType() string       { return TypeSignInCode }
func (SignInCancel) FrameType() string     { return TypeSignInCancel }
func (Docker) FrameType() string           { return TypeDocker }
func (Exec) FrameType() string             { return TypeExec }
func (SharedImageBuild) FrameType() string { return TypeImageBuild }

// --- target frames, runner -> qits-system ----------------------------------------------------

// Inventory is what the runner has. Leases and Volumes are required. Node is
// left out while nil; on decode one that is not an object reads as nil.
type Inventory struct {
	Leases  []LeaseReport
	Volumes []string
	Node    *NodeMemory
}

// LeaseReport is one lease's observed state. LeaseID and State are required.
// leaseId, state, specHash, exitCode and detail are always written; the rest
// only when non-nil (Resolvers when non-empty, ResolversStale when true). A
// blank Digest is nil, a non-blank one trimmed.
type LeaseReport struct {
	LeaseID               string
	State                 LeaseState
	SpecHash              *string
	ExitCode              *int
	Detail                *string
	OOMKills              *int64
	OOMEvents             *int64
	MemoryPeakBytes       *int64
	OOMKilled             *bool
	Resolvers             []string
	ResolversStale        bool
	MemoryLimitBytes      *int64
	Digest                *string
	MemoryLimitGeneration *int64
}

// NodeMemory is the node's memory and CPU facts; each is left out while nil.
type NodeMemory struct {
	NodeOOMKills             *int64
	KernelOOMKills           *int64
	MemoryMaxBytes           *int64
	MemoryTotalBytes         *int64
	BuilderMemoryBytes       *int64
	BuilderConcurrentBuilds  *int
	MemoryAvailableBytes     *int64
	SwapTotalBytes           *int64
	SwapFreeBytes            *int64
	MemoryPressureFullAvg300 *float64
	CPUCount                 *int
	CPULoad1                 *float64
	// CPUPressureSomeAvg10 and IOPressureFullAvg60 are shares of time, 0 to 100, in which some
	// process waited for a CPU, and in which all of them waited for a disk (qits-4386).
	CPUPressureSomeAvg10 *float64
	IOPressureFullAvg60  *float64
}

// Usage is the node's live CPU, memory and disk use (qits-3963, "usage"); each
// reading is left out while nil.
type Usage struct {
	CPUBusyPercent       *float64
	CPUCount             *int
	MemoryTotalBytes     *int64
	MemoryAvailableBytes *int64
	DiskTotalBytes       *int64
	DiskUsedBytes        *int64
}

// LoginState is the target's harness logins. An empty presence is written UNKNOWN.
type LoginState struct {
	Claude    LoginPresence
	Kimi      LoginPresence
	Agy       LoginPresence
	CheckedAt *string
	Volume    *string
}

// HealthChecked answers a HealthCheck. RequestID is left out while nil,
// Checks while empty.
type HealthChecked struct {
	OK        bool
	Detail    *string
	RequestID *string
	Checks    []CheckResult
}

// CheckResult is one check of a health report. Data is always written ({}
// when nil); its values are JSON values as Decode reads them: nil, bool,
// string, json.Number (spelled as Java spells the number), []any and
// map[string]any.
type CheckResult struct {
	Name   *string
	OK     bool
	Detail *string
	Data   map[string]any
}

// SignInProgress is a sign-in's progress. SignInID and a known State are required.
type SignInProgress struct {
	SignInID string
	Harness  *string
	State    SignInState
	URL      *string
	UserCode *string
	Detail   *string
}

// DockerResult answers a Docker frame with the same RequestID. Body is never
// null on the wire ("" for none).
type DockerResult struct {
	RequestID string
	Status    DockerStatus
	Body      string
	Truncated bool
	ExitCode  *int
	Stderr    *string
}

// ExecResult answers an Exec frame. Text is never null on the wire; Execs is
// always written.
type ExecResult struct {
	RequestID string
	Status    DockerStatus
	Detail    *string
	Text      string
	Offset    *int64
	More      bool
	Execs     []ExecReport
}

// ExecReport is one command's state. ExecID and State are required.
type ExecReport struct {
	ExecID    string
	State     ExecState
	ExitCode  *int
	OOMKilled *bool
	Detail    *string
}

// ExecExited tells qits-system a command ended, unasked; its report's fields
// are written flat after leaseId.
type ExecExited struct {
	LeaseID string
	Report  ExecReport
}

// ImageBuildResult answers a SharedImageBuild frame (qits-5338). To a BEGIN:
//   - OK with an Address: build on the shared builder there.
//   - OK without one: it cannot be had, and Detail says why; build with the
//     request's own builder.
//   - REFUSED: wait and ask again; Detail says why.
//   - NOT_FOUND: no running RELEASE lease container here.
//   - FAILED: any other failure.
//
// An END is answered OK, also for a build the runner does not know. Address and
// Detail are always written, null when nil; a blank Address is nil.
type ImageBuildResult struct {
	RequestID string
	Status    DockerStatus
	Address   *string
	Detail    *string
}

func (Inventory) FrameType() string        { return TypeInventory }
func (Usage) FrameType() string            { return TypeUsage }
func (LoginState) FrameType() string       { return TypeLoginState }
func (HealthChecked) FrameType() string    { return TypeHealthChecked }
func (SignInProgress) FrameType() string   { return TypeSignInProgress }
func (DockerResult) FrameType() string     { return TypeDockerResult }
func (ExecResult) FrameType() string       { return TypeExecResult }
func (ExecExited) FrameType() string       { return TypeExecExited }
func (ImageBuildResult) FrameType() string { return TypeImageBuildResult }

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
