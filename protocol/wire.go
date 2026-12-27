// Package protocol is the target runner's control-socket wire: every frame
// qits-system and a target runner exchange, in both directions, as typed Go
// values, and the codec that turns them into JSON text frames and back.
//
// It spells each frame exactly as the Java codec it was ported from did
// (qits-runner-protocol's RunnerCodec for the lifecycle frames,
// qits-system-runner-protocol's SystemRunnerCodec for the target frames,
// SystemRunnerAck and SystemRunnerCapabilities for the Ack and Hello
// extensions), so a frame's spelling did not change when the Go runner replaced
// the Java one:
//
//   - "type" first, then each field in the Java record's order.
//   - A nullable field is written as null, except the fields the Java codec
//     leaves out while null, empty, false or 0 (each type's doc says which).
//   - Enums are spelled as the Java constant's name.
//   - A whole double is written as Java writes it (100.0, 1.0E7), an integer
//     as its digits.
//   - Unknown fields are ignored. An unknown "type" is a *DecodeError with
//     ReasonUnknownType; a missing one ReasonMissingType; a frame the Java
//     codec refuses (a missing lease id, an enum value this version does not
//     know, a missing leases list, ...) ReasonMalformed.
//
// Maps whose key order is not the codec's own (a spec's env, an image build's
// args, the registry mirrors, a capability's labels, a check's data) are Go
// maps and are written with their keys sorted. (The Java codec kept their
// arrival order; the two agreed whenever the sender sorted them, which the
// golden frames do.)
//
// The golden frames in goldenframes are the wire's source, edited by hand with
// this codec; every one decodes here and re-encodes to the same bytes.
package protocol

// CapabilityVersion is the capability version a target runner announces in its
// Hello and qits-system echoes in its Ack (SystemRunnerProtocol.CAPABILITY_VERSION).
// A runner that reads another one in an Ack exits rather than guessing.
const CapabilityVersion = 1

// SocketPath is the control socket's path below qits-system's public url.
const SocketPath = "/system/targets/socket"

// The target runner's names for the lists the base carries across a lost
// socket: the leases it holds (Hello) and the ones the host kept (Ack).
const (
	HeldField    = "heldLeases"
	AdoptedField = "adoptedLeases"
)

// The "type" discriminator of every frame.
const (
	// runner -> host, lifecycle
	TypeHello     = "hello"
	TypeReserve   = "reserve"
	TypeHeartbeat = "heartbeat"
	// TypeUpgradeReady is UpgradeReady's "type" (qits-4786).
	TypeUpgradeReady = "upgradeReady"
	// host -> runner, lifecycle
	TypeAck         = "ack"
	TypeBacklog     = "backlog"
	TypeNothing     = "nothing"
	TypeUpgrade     = "upgrade"
	TypeRetire      = "retire"
	TypeQuarantined = "quarantined"
	TypeReinstated  = "reinstated"
	// qits-system -> runner
	TypeEstate       = "estate"
	TypeProbeLogin   = "probeLogin"
	TypeHealthCheck  = "healthCheck"
	TypeSignIn       = "signIn"
	TypeSignInCode   = "signInCode"
	TypeSignInCancel = "signInCancel"
	TypeDocker       = "docker"
	TypeExec         = "exec"
	TypeImageBuild   = "image-build" // SharedImageBuild (qits-5338)
	// runner -> qits-system
	TypeInventory        = "inventory"
	TypeLoginState       = "loginState"
	TypeHealthChecked    = "healthChecked"
	TypeSignInProgress   = "signInProgress"
	TypeDockerResult     = "docker-result"
	TypeExecResult       = "exec-result"
	TypeExecExited       = "exec-exited"
	TypeUsage            = "usage"
	TypeImageBuildResult = "image-build-result"
)

// The identity roots every name a target runner uses is derived from
// (SystemRunnerProtocol).
const (
	Kind            = "targets"
	EnvPrefix       = "QITS_SYSTEM_RUNNER_"
	LabelRoot       = "qits.system.runner"
	NamePrefix      = "qits-system-runner"
	ImageRepository = "qits/qits-system-runner"
	StateDir        = "/var/lib/qits-system-runner"
	RegisterPath    = "/system/api/targets/{id}/register"
	ServiceName     = "qits-system-runner"
	WorkLabelSuffix = "lease"
)

// Names a lease carries, as SystemRunnerProtocol spells them.
const (
	// RolePreparer is the LeaseEntry.Role of a target's standing release preparer.
	RolePreparer = "PREPARER"
	// PreparerWorkDir is where the preparer sees every request's work directory.
	PreparerWorkDir = "/work"
	// NodeGitDir is where a release container sees the node git mirror, read-only.
	NodeGitDir = "/qits-node-git"
	// ReleaseWorkKeyPrefix starts every RELEASE lease's work key: rel-<request>.
	ReleaseWorkKeyPrefix = "rel-"
	// MaxRunningExecs is how many commands run at once in one lease.
	MaxRunningExecs = 4

	EnvReleaseStep                   = "QITS_RELEASE_STEP"
	EnvNodeGitObjects                = "QITS_NODE_GIT_OBJECTS"
	EnvNodeGitMirror                 = "QITS_NODE_GIT_MIRROR"
	EnvImageBuildRegistryAuth        = "QITS_IMAGE_BUILD_REGISTRY_AUTH"
	EnvImageBuildGitURL              = "QITS_IMAGE_BUILD_GIT_URL"
	EnvImageBuildGitSHA              = "QITS_IMAGE_BUILD_GIT_SHA"
	EnvImageBuildGitToken            = "QITS_IMAGE_BUILD_GIT_TOKEN"
	EnvReleaseImageBuilder           = "QITS_RELEASE_IMAGE_BUILDER"
	EnvReleaseBuildkitRegistryConfig = "QITS_RELEASE_BUILDKIT_REGISTRY_CONFIG"
	ImageBuilderRootless             = "rootless-buildkit"
	ImageDigestPrefix                = "QITS_IMAGE_DIGEST="
	// RequiresKVM is the one value a LeaseSpec.Requires knows, and the Hello capability's key.
	RequiresKVM = "kvm"
)

// SlotType is the kind of slot a lease fills.
type SlotType string

const (
	SlotWorkspace  SlotType = "WORKSPACE"
	SlotRelease    SlotType = "RELEASE"
	SlotImageBuild SlotType = "IMAGE_BUILD"
)

// The removed slot types: an Estate lease of one is dropped on decode, so it
// never costs the node its other leases (qits-4010, qits-4213, DESK: qits-4856).
const (
	removedSlotCI    = "CI"
	removedSlotAgent = "AGENT"
	removedSlotDesk  = "DESK"
)

// DesiredState is what qits-system wants of a lease.
type DesiredState string

const (
	DesiredRunning DesiredState = "RUNNING"
	DesiredEnded   DesiredState = "ENDED"
)

// LeaseState is what a runner reports of a lease.
type LeaseState string

const (
	LeaseStarting LeaseState = "STARTING"
	LeaseRunning  LeaseState = "RUNNING"
	LeaseExited   LeaseState = "EXITED"
	LeaseFailed   LeaseState = "FAILED"
	LeaseEnded    LeaseState = "ENDED"
)

// MountPolicy is a lease spec's mount policy (qits-3510).
type MountPolicy string

const MountGitReadOnly MountPolicy = "GIT_READ_ONLY"

// HostCleanupScope is an Estate's hostCleanup (qits-4261). The codec carries
// any string; these are the two qits-system sends.
const (
	HostCleanupOwn  = "OWN"
	HostCleanupNode = "NODE"
)

// DockerOp is a docker frame's operation.
type DockerOp string

const (
	DockerListContainers   DockerOp = "LIST_CONTAINERS"
	DockerInspectContainer DockerOp = "INSPECT_CONTAINER"
	DockerLogs             DockerOp = "LOGS"
	DockerExec             DockerOp = "EXEC"
	DockerStop             DockerOp = "STOP"
	DockerRemove           DockerOp = "REMOVE"
	DockerListVolumes      DockerOp = "LIST_VOLUMES"
	DockerInspectVolume    DockerOp = "INSPECT_VOLUME"
	DockerLogPage          DockerOp = "LOG_PAGE"
	DockerDiskUsage        DockerOp = "DISK_USAGE"
	DockerVolumeSizes      DockerOp = "VOLUME_SIZES"
	DockerGCImages         DockerOp = "GC_IMAGES"
	DockerGCVolumes        DockerOp = "GC_VOLUMES"
	DockerGCBuildCache     DockerOp = "GC_BUILD_CACHE"
)

// Cleanup reports whether op is one of the three host cleanups, which carry a gc request.
func (op DockerOp) Cleanup() bool {
	return op == DockerGCImages || op == DockerGCVolumes || op == DockerGCBuildCache
}

// Named reports whether op names a container or volume in the frame's name.
func (op DockerOp) Named() bool {
	switch op {
	case DockerListContainers, DockerListVolumes, DockerDiskUsage, DockerVolumeSizes,
		DockerGCImages, DockerGCVolumes, DockerGCBuildCache:
		return false
	}
	return true
}

// DockerStatus is a docker-result's, exec-result's or image-build-result's status.
type DockerStatus string

const (
	StatusOK       DockerStatus = "OK"
	StatusNotFound DockerStatus = "NOT_FOUND"
	StatusRefused  DockerStatus = "REFUSED"
	StatusFailed   DockerStatus = "FAILED"
)

// ExecOp is an exec frame's operation (qits-3601).
type ExecOp string

const (
	ExecStart   ExecOp = "START"
	ExecStates  ExecOp = "STATES"
	ExecLogPage ExecOp = "LOG_PAGE"
	ExecCancel  ExecOp = "CANCEL"
)

// ImageBuildOp is an image-build frame's operation (qits-5338).
type ImageBuildOp string

const (
	ImageBuildBegin ImageBuildOp = "BEGIN"
	ImageBuildEnd   ImageBuildOp = "END"
)

// ExecState is one command's state in a lease.
type ExecState string

const (
	ExecStateRunning   ExecState = "RUNNING"
	ExecStateExited    ExecState = "EXITED"
	ExecStateFailed    ExecState = "FAILED"
	ExecStateCancelled ExecState = "CANCELLED"
)

// LoginPresence is a harness login's presence. Unknown or absent reads as LoginUnknown.
type LoginPresence string

const (
	LoginPresent LoginPresence = "PRESENT"
	LoginAbsent  LoginPresence = "ABSENT"
	LoginUnknown LoginPresence = "UNKNOWN"
)

// SignInState is a sign-in's progress.
type SignInState string

const (
	SignInStarting        SignInState = "STARTING"
	SignInAwaitingCode    SignInState = "AWAITING_CODE"
	SignInAwaitingBrowser SignInState = "AWAITING_BROWSER"
	SignInSucceeded       SignInState = "SUCCEEDED"
	SignInFailed          SignInState = "FAILED"
	SignInExpired         SignInState = "EXPIRED"
	SignInCancelled       SignInState = "CANCELLED"
)

// Terminal reports whether nothing follows this state for the same sign-in.
func (s SignInState) Terminal() bool {
	return s == SignInSucceeded || s == SignInFailed || s == SignInExpired || s == SignInCancelled
}

// RetireKind is what a retirement is. Absent or unknown reads as RetireSuperseded.
type RetireKind string

const (
	RetireSuperseded RetireKind = "SUPERSEDED"
	RetireDeleted    RetireKind = "DELETED"
)

// The enum values each type knows, in the Java constants' order.
var (
	slotTypes     = []SlotType{SlotWorkspace, SlotRelease, SlotImageBuild}
	desiredStates = []DesiredState{DesiredRunning, DesiredEnded}
	leaseStates   = []LeaseState{LeaseStarting, LeaseRunning, LeaseExited, LeaseFailed, LeaseEnded}
	mountPolicies = []MountPolicy{MountGitReadOnly}
	dockerOps     = []DockerOp{DockerListContainers, DockerInspectContainer, DockerLogs, DockerExec,
		DockerStop, DockerRemove, DockerListVolumes, DockerInspectVolume, DockerLogPage,
		DockerDiskUsage, DockerVolumeSizes, DockerGCImages, DockerGCVolumes, DockerGCBuildCache}
	dockerStatuses = []DockerStatus{StatusOK, StatusNotFound, StatusRefused, StatusFailed}
	execOps        = []ExecOp{ExecStart, ExecStates, ExecLogPage, ExecCancel}
	imageBuildOps  = []ImageBuildOp{ImageBuildBegin, ImageBuildEnd}
	execStates     = []ExecState{ExecStateRunning, ExecStateExited, ExecStateFailed, ExecStateCancelled}
	loginPresences = []LoginPresence{LoginPresent, LoginAbsent, LoginUnknown}
	signInStates   = []SignInState{SignInStarting, SignInAwaitingCode, SignInAwaitingBrowser,
		SignInSucceeded, SignInFailed, SignInExpired, SignInCancelled}
)

// DockerOps is every docker op this version knows, in the Java constants' order.
func DockerOps() []DockerOp { return append([]DockerOp(nil), dockerOps...) }

// SlotTypes is every slot type this version knows, in the Java constants' order.
func SlotTypes() []SlotType { return append([]SlotType(nil), slotTypes...) }

// SignInStates is every sign-in state this version knows, in the Java constants' order.
func SignInStates() []SignInState { return append([]SignInState(nil), signInStates...) }

func known[T ~string](v T, all []T) bool {
	for _, a := range all {
		if a == v {
			return true
		}
	}
	return false
}
