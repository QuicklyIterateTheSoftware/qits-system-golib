package protocol

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// Reason is why a text frame could not be decoded (RunnerDecodeException.Reason).
type Reason string

const (
	// ReasonMissingType: the frame has no "type".
	ReasonMissingType Reason = "MISSING_TYPE"
	// ReasonUnknownType: no frame of this version has that "type". A receiver drops it.
	ReasonUnknownType Reason = "UNKNOWN_TYPE"
	// ReasonMalformed: the type is known and the frame is not one of it, or the text is not JSON.
	ReasonMalformed Reason = "MALFORMED"
)

// DecodeError is a frame Decode refuses.
type DecodeError struct {
	Reason Reason
	// Type is the frame's "type", or "" when it has none.
	Type    string
	Message string
}

func (e *DecodeError) Error() string { return e.Message }

// IsUnknownType reports whether err is a frame of a type this version does not know.
func IsUnknownType(err error) bool {
	var d *DecodeError
	return errors.As(err, &d) && d.Reason == ReasonUnknownType
}

// Encode writes frame as its JSON text, byte for byte as the Java codec writes
// it. It refuses a frame the Java records refuse to be built (a lease entry
// without its lease id, an enum value this version does not know, ...).
// frame is a value (Estate, not *Estate), as Decode answers it.
func Encode(frame Frame) (data []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			m, ok := r.(malformed)
			if !ok {
				panic(r)
			}
			data, err = nil, fmt.Errorf("protocol: cannot encode %T: %s", frame, m.msg)
		}
	}()
	return marshal(encode(frame)), nil
}

// Decode reads one JSON text frame. It returns a *DecodeError for a frame it
// cannot read; see Reason.
func Decode(data []byte) (frame Frame, err error) {
	v, perr := parse(data)
	if perr != nil {
		return nil, &DecodeError{Reason: ReasonMalformed, Message: "malformed runner message: " + perr.Error()}
	}
	o, ok := v.(*object)
	if !ok {
		return nil, &DecodeError{Reason: ReasonMalformed, Message: "a runner message is a JSON object"}
	}
	t := str(o, "type")
	if t == nil {
		return nil, &DecodeError{Reason: ReasonMissingType, Message: "runner message has no 'type' field"}
	}
	typ := *t
	defer func() {
		if r := recover(); r != nil {
			m, ok := r.(malformed)
			if !ok {
				panic(r)
			}
			frame, err = nil, &DecodeError{Reason: ReasonMalformed, Type: typ,
				Message: "malformed runner '" + typ + "' message: " + m.msg}
		}
	}()
	dec, ok := decoders[typ]
	if !ok {
		return nil, &DecodeError{Reason: ReasonUnknownType, Type: typ, Message: "unknown runner message type: " + typ}
	}
	return dec(o), nil
}

// --- encoding --------------------------------------------------------------------------------

func encode(frame Frame) *object {
	m := newObject().put("type", frame.FrameType())
	switch f := frame.(type) {
	case Hello:
		m.put("runnerVersion", f.RunnerVersion)
		m.put("capabilityVersion", f.CapabilityVersion)
		m.put("slots", f.Slots)
		if f.Capabilities == nil {
			m.put("capabilities", nil)
		} else {
			c := f.Capabilities
			caps := newObject().
				put("docker", c.Docker).
				put("arch", c.Arch).
				put("os", c.OS).
				put("labels", newObject()).
				put("slots", c.Slots).
				put("engineId", c.EngineID).
				put("hostname", c.Hostname).
				put("credentialVolume", c.CredentialVolume).
				put("buildkit", c.Buildkit).
				put("releaseIsolation", c.ReleaseIsolation).
				put("projectSessions", c.ProjectSessions).
				put("kvm", c.KVM).
				put("pullsBeforeDrain", c.PullsBeforeDrain)
			if c.RenewsSignIn {
				caps.put("renewsSignIn", true)
			}
			if c.SharedBuilder {
				caps.put("sharedBuilder", true)
			}
			m.put("capabilities", caps)
		}
		if len(f.HeldLeases) > 0 {
			m.put(HeldField, f.HeldLeases)
		}
	case Reserve, Heartbeat, Nothing, ProbeLogin:
	case UpgradeReady:
		m.put("version", f.Version)
	case Ack:
		m.put("capabilityVersion", f.CapabilityVersion)
		m.put("slots", f.Slots)
		images := newObject().put("workspace", f.SlotImages.Workspace)
		images.putPresent("release", f.SlotImages.Release)
		m.put("slotImages", images)
		m.put("probeImage", f.ProbeImage)
		m.put("registryMirrors", f.RegistryMirrors)
		if f.NodeMirror != nil {
			m.put("nodeMirror", encodeNodeMirror(*f.NodeMirror))
		}
		if f.NodeMirrorResets != nil {
			m.put("nodeMirrorResets", encodeResets(*f.NodeMirrorResets))
		}
		if f.BuilderMemory != nil && *f.BuilderMemory > 0 {
			m.put("builderMemory", *f.BuilderMemory)
		}
		if f.AdoptedLeases != nil {
			m.put(AdoptedField, f.AdoptedLeases)
		}
	case Backlog:
		m.put("queued", f.Queued)
	case Upgrade:
		m.put("version", f.Version).put("image", f.Image).put("sha256", f.SHA256)
	case Retire:
		m.put("reason", f.Reason)
		if f.Kind != "" && f.Kind != RetireSuperseded {
			if f.Kind != RetireDeleted {
				refuse("unknown retire kind: %s", f.Kind)
			}
			m.put("kind", string(f.Kind))
		}
	case Quarantined:
		m.put("reason", f.Reason).put("since", f.Since)
	case Reinstated:
		m.put("by", f.By)
	case Estate:
		leases := make([]any, len(f.Leases))
		for i, e := range f.Leases {
			leases[i] = encodeEntry(e)
		}
		m.put("leases", leases)
		m.put("purges", orEmpty(f.Purges))
		m.put("warmImages", orEmpty(f.WarmImages))
		m.put("workVolumes", orEmpty(f.WorkVolumes))
		m.putPresent("hostCleanup", f.HostCleanup)
	case HealthCheck:
		m.putPresent("requestId", f.RequestID)
	case SignIn:
		m.put("signInId", f.SignInID).put("harness", f.Harness)
		if f.Renew {
			m.put("renew", true)
		}
	case SignInCode:
		m.put("signInId", f.SignInID).put("code", f.Code)
	case SignInCancel:
		m.put("signInId", f.SignInID)
	case Docker:
		m.put("requestId", encodeUUID(f.RequestID, "docker request"))
		m.put("op", string(checkKnown(f.Op, dockerOps, "op")))
		m.put("name", f.Name)
		m.put("tail", f.Tail)
		m.put("since", f.Since)
		m.put("argv", f.Argv)
		m.put("timeoutSeconds", f.TimeoutSeconds)
		m.putPresent("gc", f.GC)
	case Exec:
		f = checkExec(f)
		m.put("requestId", encodeUUID(f.RequestID, "exec request"))
		m.put("op", string(f.Op))
		m.put("leaseId", f.LeaseID)
		m.put("execId", f.ExecID)
		m.put("argv", f.Argv)
		m.put("env", orEmptyMap(f.Env))
		m.put("workdir", f.Workdir)
		m.put("offset", f.Offset)
		m.put("workVolume", f.WorkVolume)
		m.put("secretEnv", f.SecretEnv)
		if len(f.ExecIDs) == 0 {
			m.put("execIds", nil)
		} else {
			m.put("execIds", f.ExecIDs)
		}
		if f.SecretFiles {
			m.put("secretFiles", true)
		}
	case SharedImageBuild:
		f = checkSharedImageBuild(f)
		m.put("requestId", encodeUUID(f.RequestID, "image build request"))
		m.put("op", string(f.Op))
		m.put("leaseId", f.LeaseID)
		m.put("buildId", f.BuildID)
		m.put("image", f.Image)
	case Inventory:
		leases := make([]any, len(f.Leases))
		for i, r := range f.Leases {
			leases[i] = encodeReport(r)
		}
		m.put("leases", leases)
		m.put("volumes", orEmpty(f.Volumes))
		if f.Node != nil {
			n := f.Node
			m.put("node", newObject().
				putPresent("nodeOomKills", n.NodeOOMKills).
				putPresent("kernelOomKills", n.KernelOOMKills).
				putPresent("memoryMaxBytes", n.MemoryMaxBytes).
				putPresent("memoryTotalBytes", n.MemoryTotalBytes).
				putPresent("builderMemoryBytes", n.BuilderMemoryBytes).
				putPresent("builderConcurrentBuilds", n.BuilderConcurrentBuilds).
				putPresent("memoryAvailableBytes", n.MemoryAvailableBytes).
				putPresent("swapTotalBytes", n.SwapTotalBytes).
				putPresent("swapFreeBytes", n.SwapFreeBytes).
				putPresent("memoryPressureFullAvg300", n.MemoryPressureFullAvg300).
				putPresent("cpuCount", n.CPUCount).
				putPresent("cpuLoad1", n.CPULoad1).
				putPresent("cpuPressureSomeAvg10", n.CPUPressureSomeAvg10).
				putPresent("ioPressureFullAvg60", n.IOPressureFullAvg60))
		}
	case Usage:
		m.putPresent("cpuBusyPercent", f.CPUBusyPercent).
			putPresent("cpuCount", f.CPUCount).
			putPresent("memoryTotalBytes", f.MemoryTotalBytes).
			putPresent("memoryAvailableBytes", f.MemoryAvailableBytes).
			putPresent("diskTotalBytes", f.DiskTotalBytes).
			putPresent("diskUsedBytes", f.DiskUsedBytes)
	case LoginState:
		m.put("claude", string(presence(f.Claude)))
		m.put("kimi", string(presence(f.Kimi)))
		m.put("agy", string(presence(f.Agy)))
		m.put("checkedAt", f.CheckedAt)
		m.put("volume", f.Volume)
	case HealthChecked:
		m.put("ok", f.OK).put("detail", f.Detail)
		m.putPresent("requestId", f.RequestID)
		if len(f.Checks) > 0 {
			checks := make([]any, len(f.Checks))
			for i, c := range f.Checks {
				data := c.Data
				if data == nil {
					data = map[string]any{}
				}
				checks[i] = newObject().put("name", c.Name).put("ok", c.OK).put("detail", c.Detail).put("data", data)
			}
			m.put("checks", checks)
		}
	case SignInProgress:
		m.put("signInId", f.SignInID)
		m.put("harness", f.Harness)
		m.put("state", string(checkKnown(f.State, signInStates, "state")))
		m.put("url", f.URL).put("userCode", f.UserCode).put("detail", f.Detail)
	case DockerResult:
		m.put("requestId", encodeUUID(f.RequestID, "docker result"))
		m.put("status", string(checkKnown(f.Status, dockerStatuses, "status")))
		m.put("body", f.Body)
		m.put("truncated", f.Truncated)
		m.put("exitCode", f.ExitCode)
		m.put("stderr", f.Stderr)
	case ExecResult:
		m.put("requestId", encodeUUID(f.RequestID, "exec result"))
		m.put("status", string(checkKnown(f.Status, dockerStatuses, "status")))
		m.put("detail", f.Detail)
		m.put("text", f.Text)
		m.put("offset", f.Offset)
		m.put("more", f.More)
		execs := make([]any, len(f.Execs))
		for i, r := range f.Execs {
			execs[i] = encodeExecReport(newObject(), r)
		}
		m.put("execs", execs)
	case ExecExited:
		if isBlank(f.LeaseID) {
			refuse("an exec-exited frame names no lease")
		}
		m.put("leaseId", f.LeaseID)
		encodeExecReport(m, f.Report)
	case ImageBuildResult:
		m.put("requestId", encodeUUID(f.RequestID, "image build result"))
		m.put("status", string(checkKnown(f.Status, dockerStatuses, "status")))
		m.put("address", nonBlank(f.Address))
		m.put("detail", f.Detail)
	default:
		refuse("not a frame this codec knows: %T", frame)
	}
	return m
}

func encodeNodeMirror(n NodeMirror) *object {
	m := newObject().put("git", n.Git)
	if !n.Any() {
		return m
	}
	if n.Artifacts {
		m.put("artifacts", true)
	}
	if n.Images {
		m.put("images", true)
	}
	m.put("image", n.Image).
		put("clientId", n.ClientID).
		put("clientSecret", n.ClientSecret).
		put("tokenUrl", n.TokenURL).
		put("githostUrl", n.GithostURL).
		put("eventsUrl", n.EventsURL).
		put("projectsUrl", n.ProjectsURL).
		putPresent("registryUrl", n.RegistryURL).
		putPresent("mirrorUrl", n.MirrorURL).
		putPresent("imageMirrorUrl", n.ImageMirrorURL).
		putPresent("goModulePrefix", n.GoModulePrefix)
	return m
}

func encodeResets(r NodeMirrorResets) *object {
	checkResets(r)
	m := newObject().put("git", r.Git)
	if r.Artifacts > 0 {
		m.put("artifacts", r.Artifacts)
	}
	if r.Images > 0 {
		m.put("images", r.Images)
	}
	return m
}

func encodeEntry(e LeaseEntry) *object {
	e = checkEntry(e)
	m := newObject().
		put("leaseId", e.LeaseID).
		put("slotType", string(e.SlotType)).
		put("desired", string(e.Desired))
	if e.Spec == nil {
		m.put("spec", nil)
	} else {
		m.put("spec", encodeSpec(*e.Spec))
	}
	m.put("specHash", e.SpecHash)
	m.put("workVolume", e.WorkVolume)
	if e.Adopt == nil {
		m.put("adopt", nil)
	} else {
		m.put("adopt", newObject().put("container", e.Adopt.Container).put("volume", e.Adopt.Volume))
	}
	if e.Generation != 0 {
		m.put("generation", e.Generation)
	}
	m.putPresent("memory", e.Memory)
	m.putPresent("role", e.Role)
	if e.Repository != nil {
		m.put("repository", newObject().put("projectId", e.Repository.ProjectID).put("name", e.Repository.Name))
	}
	if e.ImageBuild != nil {
		b := *e.ImageBuild
		ib := newObject().
			putPresent("worktree", b.Worktree).
			putPresent("context", b.Context).
			putPresent("dockerfileDir", b.DockerfileDir).
			putPresent("dockerfile", b.Dockerfile).
			putPresent("target", b.Target).
			putPresent("image", b.Image)
		if b.Push {
			ib.put("push", true)
		}
		ib.putPresent("outputDir", b.OutputDir)
		if len(b.BuildArgs) > 0 {
			ib.put("buildArgs", b.BuildArgs)
		}
		if len(b.Tags) > 0 {
			ib.put("tags", b.Tags)
		}
		ib.putPresent("cacheFrom", b.CacheFrom)
		if b.CacheInline {
			ib.put("cacheInline", true)
		}
		m.put("imageBuild", ib)
	}
	if e.MemoryGeneration != 0 {
		m.put("memoryGeneration", e.MemoryGeneration)
	}
	return m
}

func encodeSpec(s LeaseSpec) *object {
	m := newObject().
		put("image", s.Image).
		put("env", orEmptyMap(s.Env)).
		put("user", s.User).
		put("limits", newObject().
			put("memory", s.Limits.Memory).
			put("memorySwap", s.Limits.MemorySwap).
			put("pidsLimit", s.Limits.PidsLimit).
			put("cpus", s.Limits.CPUs).
			put("oomScoreAdj", s.Limits.OOMScoreAdj))
	if s.MountPolicy != nil {
		m.put("mountPolicy", string(*s.MountPolicy))
	}
	if len(s.Requires) > 0 {
		m.put("requires", s.Requires)
	}
	m.putPresent("project", s.Project)
	return m
}

func encodeReport(r LeaseReport) *object {
	r = checkReport(r)
	m := newObject().
		put("leaseId", r.LeaseID).
		put("state", string(r.State)).
		put("specHash", r.SpecHash).
		put("exitCode", r.ExitCode).
		put("detail", r.Detail).
		putPresent("oomKills", r.OOMKills).
		putPresent("oomEvents", r.OOMEvents).
		putPresent("memoryPeakBytes", r.MemoryPeakBytes).
		putPresent("oomKilled", r.OOMKilled)
	if len(r.Resolvers) > 0 {
		m.put("resolvers", r.Resolvers)
	}
	if r.ResolversStale {
		m.put("resolversStale", true)
	}
	m.putPresent("memoryLimitBytes", r.MemoryLimitBytes).
		putPresent("digest", r.Digest).
		putPresent("memoryLimitGeneration", r.MemoryLimitGeneration)
	return m
}

func encodeExecReport(m *object, r ExecReport) *object {
	checkExecReport(r)
	return m.put("execId", r.ExecID).
		put("state", string(r.State)).
		put("exitCode", r.ExitCode).
		put("oomKilled", r.OOMKilled).
		put("detail", r.Detail)
}

func encodeUUID(id, what string) string {
	if id == "" {
		refuse("a %s has no requestId", what)
	}
	c, ok := canonicalUUID(id)
	if !ok {
		refuse("requestId is not a uuid: %s", id)
	}
	return c
}

func checkKnown[T ~string](v T, all []T, key string) T {
	if !known(v, all) {
		refuse("unknown %s: %s", key, v)
	}
	return v
}

func presence(p LoginPresence) LoginPresence {
	if p == "" {
		return LoginUnknown
	}
	return checkKnown(p, loginPresences, "login presence")
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func orEmptyMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

// --- the records' own checks, shared by encoding and decoding ----------------------------------

// checkEntry is LeaseEntry's constructor: it refuses what the Java record
// refuses and answers the entry as the record keeps it.
func checkEntry(e LeaseEntry) LeaseEntry {
	if isBlank(e.LeaseID) {
		refuse("a lease entry names no lease")
	}
	checkKnown(e.SlotType, slotTypes, "slotType")
	checkKnown(e.Desired, desiredStates, "desired")
	if e.Desired == DesiredRunning {
		if e.Spec == nil {
			refuse("a running lease entry has no spec")
		}
		if e.SpecHash == nil || isBlank(*e.SpecHash) {
			refuse("a running lease entry has no spec hash")
		}
	}
	if e.Spec != nil {
		checkSpec(*e.Spec)
	}
	if e.Generation < 0 {
		refuse("a lease entry's generation is negative: %d", e.Generation)
	}
	if e.MemoryGeneration < 0 {
		refuse("a lease entry's memory generation is negative: %d", e.MemoryGeneration)
	}
	e.Memory = nonBlank(e.Memory)
	e.Role = nonBlank(e.Role)
	if e.Repository != nil && !readableRepository(*e.Repository) {
		refuse("not a repository a lease can name: %s/%s", e.Repository.ProjectID, e.Repository.Name)
	}
	if e.ImageBuild != nil {
		e.ImageBuild = Ptr(checkImageBuild(*e.ImageBuild))
	}
	return e
}

func checkSpec(s LeaseSpec) {
	if isBlank(s.Image) {
		refuse("a lease spec names no image")
	}
	if s.MountPolicy != nil {
		checkKnown(*s.MountPolicy, mountPolicies, "spec.mountPolicy")
	}
	if s.Project != nil && !projectID.MatchString(*s.Project) {
		refuse("spec.project is not a project id: %s", *s.Project)
	}
}

func readableRepository(r LeaseRepository) bool {
	return repositorySegment.MatchString(r.ProjectID) &&
		repositorySegment.MatchString(r.Name) && !strings.HasSuffix(r.Name, ".git")
}

// checkImageBuild is ImageBuild's constructor: trimmed fields, each checked.
func checkImageBuild(b ImageBuild) ImageBuild {
	b.Worktree = normalizePath("worktree", b.Worktree)
	b.Context = normalizePath("context", b.Context)
	b.DockerfileDir = normalizePath("dockerfileDir", b.DockerfileDir)
	b.Dockerfile = normalizeFile("dockerfile", b.Dockerfile)
	b.Target = normalizePattern("target", b.Target, safeTarget.MatchString)
	b.Image = normalizePattern("image", b.Image, safeImage.MatchString)
	b.OutputDir = normalizePath("outputDir", b.OutputDir)
	if b.Push && b.Image == nil {
		refuse("imageBuild.image is required when push is true")
	}
	if b.Push && b.OutputDir != nil {
		refuse("imageBuild cannot both push and export outputDir")
	}
	b.CacheFrom = normalizePattern("cacheFrom", b.CacheFrom, safeImage.MatchString)
	if len(b.Tags) == 0 {
		b.Tags = nil
	} else {
		tags := make([]string, len(b.Tags))
		for i, t := range b.Tags {
			v := normalizePattern("tags", &t, safeImage.MatchString)
			if v == nil {
				refuse("imageBuild.tags entries must not be blank")
			}
			tags[i] = *v
		}
		b.Tags = tags
		if !b.Push {
			refuse("imageBuild.tags require push to be true")
		}
	}
	for k, v := range b.BuildArgs {
		if !safeArgKey.MatchString(k) {
			refuse("invalid imageBuild buildArg key: %s", k)
		}
		for _, c := range v {
			if c == 0 || c == '\n' || c == '\r' {
				refuse("invalid imageBuild buildArg value for %s", k)
			}
		}
	}
	return b
}

func normalizePath(field string, v *string) *string {
	if v == nil || isBlank(*v) {
		return nil
	}
	s := javaStrip(*v)
	if s[0] == '/' || strings.Contains(s, "..") || !safePath.MatchString(s) {
		refuse("imageBuild.%s is not a safe relative path: %s", field, s)
	}
	return &s
}

func normalizeFile(field string, v *string) *string {
	if v == nil || isBlank(*v) {
		return nil
	}
	s := javaStrip(*v)
	if s == "." || s == ".." || !safeFile.MatchString(s) {
		refuse("imageBuild.%s is not a safe filename: %s", field, s)
	}
	return &s
}

func normalizePattern(field string, v *string, ok func(string) bool) *string {
	if v == nil || isBlank(*v) {
		return nil
	}
	s := javaStrip(*v)
	if !ok(s) {
		refuse("imageBuild.%s is invalid: %s", field, s)
	}
	return &s
}

func nonBlank(s *string) *string {
	if s == nil || isBlank(*s) {
		return nil
	}
	return s
}

func checkReport(r LeaseReport) LeaseReport {
	if isBlank(r.LeaseID) {
		refuse("a lease report names no lease")
	}
	checkKnown(r.State, leaseStates, "state")
	if r.Digest != nil {
		if isBlank(*r.Digest) {
			r.Digest = nil
		} else {
			r.Digest = Ptr(javaStrip(*r.Digest))
		}
	}
	return r
}

func checkExecReport(r ExecReport) {
	if isBlank(r.ExecID) {
		refuse("an exec report names no exec")
	}
	checkKnown(r.State, execStates, "state")
}

func checkExec(e Exec) Exec {
	checkKnown(e.Op, execOps, "op")
	if isBlank(e.LeaseID) {
		refuse("an exec request names no lease")
	}
	if e.Op != ExecStates && (e.ExecID == nil || isBlank(*e.ExecID)) {
		refuse("an exec request names no exec")
	}
	if e.Op == ExecStart && len(e.Argv) == 0 {
		refuse("an exec start has no command")
	}
	if e.Offset != nil && *e.Offset < 0 {
		refuse("an exec log offset is negative: %d", *e.Offset)
	}
	if e.WorkVolume != nil && isBlank(*e.WorkVolume) {
		e.WorkVolume = nil
	}
	return e
}

func checkSharedImageBuild(b SharedImageBuild) SharedImageBuild {
	checkKnown(b.Op, imageBuildOps, "op")
	if isBlank(b.LeaseID) {
		refuse("an image build request names no lease")
	}
	if isBlank(b.BuildID) {
		refuse("an image build request names no build")
	}
	b.Image = nonBlank(b.Image)
	if b.Op == ImageBuildEnd {
		b.Image = nil
	} else if b.Image == nil {
		refuse("an image build begin names no image")
	}
	return b
}

func checkResets(r NodeMirrorResets) {
	if r.Git < 0 || r.Artifacts < 0 || r.Images < 0 {
		refuse("nodeMirrorResets: a generation is negative")
	}
}

// --- decoding --------------------------------------------------------------------------------

var decoders map[string]func(*object) Frame

func init() {
	decoders = map[string]func(*object) Frame{
		TypeHello:        decodeHello,
		TypeReserve:      func(*object) Frame { return Reserve{} },
		TypeHeartbeat:    func(*object) Frame { return Heartbeat{} },
		TypeUpgradeReady: func(o *object) Frame { return UpgradeReady{Version: str(o, "version")} },
		TypeAck:          decodeAck,
		TypeBacklog:      func(o *object) Frame { return Backlog{Queued: intVal(o, "queued")} },
		TypeNothing:      func(*object) Frame { return Nothing{} },
		TypeUpgrade: func(o *object) Frame {
			return Upgrade{Version: str(o, "version"), Image: str(o, "image"), SHA256: str(o, "sha256")}
		},
		TypeRetire: func(o *object) Frame {
			kind := RetireSuperseded
			if k := str(o, "kind"); k != nil && *k == string(RetireDeleted) {
				kind = RetireDeleted
			}
			return Retire{Reason: str(o, "reason"), Kind: kind}
		},
		TypeQuarantined: func(o *object) Frame { return Quarantined{Reason: str(o, "reason"), Since: str(o, "since")} },
		TypeReinstated:  func(o *object) Frame { return Reinstated{By: str(o, "by")} },

		TypeEstate:      decodeEstate,
		TypeProbeLogin:  func(*object) Frame { return ProbeLogin{} },
		TypeHealthCheck: func(o *object) Frame { return HealthCheck{RequestID: str(o, "requestId")} },
		TypeSignIn: func(o *object) Frame {
			return SignIn{SignInID: required(o, "signInId"), Harness: required(o, "harness"), Renew: boolVal(o, "renew")}
		},
		TypeSignInCode: func(o *object) Frame {
			return SignInCode{SignInID: required(o, "signInId"), Code: required(o, "code")}
		},
		TypeSignInCancel: func(o *object) Frame { return SignInCancel{SignInID: required(o, "signInId")} },
		TypeDocker: func(o *object) Frame {
			return Docker{
				RequestID:      uuid(o, "requestId"),
				Op:             constant(o, "op", dockerOps),
				Name:           str(o, "name"),
				Tail:           integer(o, "tail"),
				Since:          str(o, "since"),
				Argv:           stringListOrNil(o, "argv"),
				TimeoutSeconds: integer(o, "timeoutSeconds"),
				GC:             str(o, "gc"),
			}
		},
		TypeExec: decodeExec,
		TypeImageBuild: func(o *object) Frame {
			return checkSharedImageBuild(SharedImageBuild{
				RequestID: uuid(o, "requestId"),
				Op:        constant(o, "op", imageBuildOps),
				LeaseID:   required(o, "leaseId"),
				BuildID:   required(o, "buildId"),
				Image:     str(o, "image"),
			})
		},

		TypeInventory: decodeInventory,
		TypeUsage: func(o *object) Frame {
			return Usage{
				CPUBusyPercent:       double(o, "cpuBusyPercent"),
				CPUCount:             integer(o, "cpuCount"),
				MemoryTotalBytes:     long(o, "memoryTotalBytes"),
				MemoryAvailableBytes: long(o, "memoryAvailableBytes"),
				DiskTotalBytes:       long(o, "diskTotalBytes"),
				DiskUsedBytes:        long(o, "diskUsedBytes"),
			}
		},
		TypeLoginState: func(o *object) Frame {
			return LoginState{
				Claude:    presenceFromWire(str(o, "claude")),
				Kimi:      presenceFromWire(str(o, "kimi")),
				Agy:       presenceFromWire(str(o, "agy")),
				CheckedAt: str(o, "checkedAt"),
				Volume:    str(o, "volume"),
			}
		},
		TypeHealthChecked: decodeHealthChecked,
		TypeSignInProgress: func(o *object) Frame {
			return SignInProgress{
				SignInID: required(o, "signInId"),
				Harness:  str(o, "harness"),
				State:    constant(o, "state", signInStates),
				URL:      str(o, "url"),
				UserCode: str(o, "userCode"),
				Detail:   str(o, "detail"),
			}
		},
		TypeDockerResult: func(o *object) Frame {
			r := DockerResult{
				RequestID: uuid(o, "requestId"),
				Status:    constant(o, "status", dockerStatuses),
				Truncated: boolVal(o, "truncated"),
				ExitCode:  integer(o, "exitCode"),
				Stderr:    str(o, "stderr"),
			}
			if b := str(o, "body"); b != nil {
				r.Body = *b
			}
			return r
		},
		TypeExecResult: decodeExecResult,
		TypeImageBuildResult: func(o *object) Frame {
			return ImageBuildResult{
				RequestID: uuid(o, "requestId"),
				Status:    constant(o, "status", dockerStatuses),
				Address:   nonBlank(str(o, "address")),
				Detail:    str(o, "detail"),
			}
		},
		TypeExecExited: func(o *object) Frame {
			f := ExecExited{
				LeaseID: required(o, "leaseId"),
				Report: ExecReport{
					ExecID:    required(o, "execId"),
					State:     constant(o, "state", execStates),
					ExitCode:  integer(o, "exitCode"),
					OOMKilled: boolPtr(o, "oomKilled"),
					Detail:    str(o, "detail"),
				},
			}
			return f
		},
	}
}

func decodeHello(o *object) Frame {
	h := Hello{
		RunnerVersion:     str(o, "runnerVersion"),
		CapabilityVersion: intVal(o, "capabilityVersion"),
		Slots:             intVal(o, "slots"),
	}
	if c := obj(o, "capabilities"); c != nil {
		obj(c, "labels") // read as the base reads it: a labels that is not an object is malformed
		h.Capabilities = &Capabilities{
			Docker:           boolVal(c, "docker"),
			Arch:             str(c, "arch"),
			OS:               str(c, "os"),
			Slots:            intVal(c, "slots"),
			EngineID:         str(c, "engineId"),
			Hostname:         str(c, "hostname"),
			CredentialVolume: str(c, "credentialVolume"),
			Buildkit:         boolVal(c, "buildkit"),
			ReleaseIsolation: boolVal(c, "releaseIsolation"),
			ProjectSessions:  boolVal(c, "projectSessions"),
			KVM:              boolVal(c, "kvm"),
			PullsBeforeDrain: boolVal(c, "pullsBeforeDrain"),
			RenewsSignIn:     boolVal(c, "renewsSignIn"),
			SharedBuilder:    boolVal(c, "sharedBuilder"),
		}
	}
	h.HeldLeases = stringList(o, HeldField)
	return h
}

func decodeAck(o *object) Frame {
	a := Ack{
		CapabilityVersion: intVal(o, "capabilityVersion"),
		Slots:             intVal(o, "slots"),
		AdoptedLeases:     stringListOrNil(o, AdoptedField),
	}
	if images := obj(o, "slotImages"); images != nil {
		a.SlotImages = SlotImages{
			Workspace: str(images, "workspace"),
			Release:   str(images, "release"),
		}
	}
	a.ProbeImage = str(o, "probeImage")
	a.RegistryMirrors = nullableStringMap(o, "registryMirrors")
	if mirror := obj(o, "nodeMirror"); mirror != nil {
		a.NodeMirror = Ptr(decodeNodeMirror(mirror))
	}
	if resets := obj(o, "nodeMirrorResets"); resets != nil {
		r := NodeMirrorResets{
			Git:       generation(resets, "git"),
			Artifacts: generation(resets, "artifacts"),
			Images:    generation(resets, "images"),
		}
		checkResets(r)
		a.NodeMirrorResets = &r
	}
	if n, ok := number(o, "builderMemory"); ok {
		d := n.doubleValue()
		if d < 0 || d != math.RoundToEven(d) || d > math.MaxInt32 {
			refuse("builderMemory is not a whole number of MB: %s", javaDoubleString(d, false))
		}
		if mb := int(d); mb > 0 {
			a.BuilderMemory = &mb
		}
	}
	return a
}

func decodeNodeMirror(o *object) NodeMirror {
	flag := func(key string) bool {
		v := o.get(key)
		if v == nil {
			return false
		}
		b, ok := v.(bool)
		if !ok {
			refuse("nodeMirror.%s is not a boolean: %s", key, javaToString(v))
		}
		return b
	}
	git, artifacts, images := flag("git"), flag("artifacts"), flag("images")
	if !git && !artifacts && !images {
		return NodeMirror{}
	}
	return NodeMirror{
		Git:            git,
		Artifacts:      artifacts,
		Images:         images,
		Image:          str(o, "image"),
		ClientID:       str(o, "clientId"),
		ClientSecret:   str(o, "clientSecret"),
		TokenURL:       str(o, "tokenUrl"),
		GithostURL:     str(o, "githostUrl"),
		EventsURL:      str(o, "eventsUrl"),
		ProjectsURL:    str(o, "projectsUrl"),
		RegistryURL:    str(o, "registryUrl"),
		MirrorURL:      str(o, "mirrorUrl"),
		ImageMirrorURL: str(o, "imageMirrorUrl"),
		GoModulePrefix: str(o, "goModulePrefix"),
	}
}

func generation(o *object, key string) int64 {
	n, ok := number(o, key)
	if !ok {
		return 0
	}
	if !n.integer && n.f != math.RoundToEven(n.f) {
		refuse("nodeMirrorResets.%s is not a whole number: %s", key, javaDoubleString(n.f, false))
	}
	return n.longValue()
}

func decodeEstate(o *object) Frame {
	var leases []LeaseEntry
	for _, l := range objects(o, "leases") {
		if t := str(l, "slotType"); t != nil && (*t == removedSlotCI || *t == removedSlotAgent || *t == removedSlotDesk) {
			continue
		}
		leases = append(leases, decodeEntry(l))
	}
	if leases == nil {
		leases = []LeaseEntry{}
	}
	return Estate{
		Leases:      leases,
		Purges:      stringList(o, "purges"),
		WarmImages:  stringList(o, "warmImages"),
		WorkVolumes: stringList(o, "workVolumes"),
		HostCleanup: str(o, "hostCleanup"),
	}
}

func decodeEntry(o *object) LeaseEntry {
	e := LeaseEntry{
		LeaseID:  required(o, "leaseId"),
		SlotType: constant(o, "slotType", slotTypes),
		Desired:  constant(o, "desired", desiredStates),
	}
	if s := obj(o, "spec"); s != nil {
		e.Spec = Ptr(decodeSpec(s))
	}
	e.SpecHash = str(o, "specHash")
	if e.Desired == DesiredRunning {
		if e.Spec == nil {
			refuse("spec is missing")
		}
		if e.SpecHash == nil || isBlank(*e.SpecHash) {
			refuse("specHash is missing")
		}
	}
	e.WorkVolume = str(o, "workVolume")
	if a := obj(o, "adopt"); a != nil {
		e.Adopt = &Adopt{Container: str(a, "container"), Volume: str(a, "volume")}
	}
	if g := long(o, "generation"); g != nil {
		e.Generation = *g
	}
	if g := long(o, "memoryGeneration"); g != nil {
		e.MemoryGeneration = *g
	}
	e.Memory = str(o, "memory")
	e.Role = str(o, "role")
	e.Repository = decodeRepository(o)
	if b := obj(o, "imageBuild"); b != nil {
		ib := ImageBuild{
			Worktree:      str(b, "worktree"),
			Context:       str(b, "context"),
			DockerfileDir: str(b, "dockerfileDir"),
			Dockerfile:    str(b, "dockerfile"),
			Target:        str(b, "target"),
			Image:         str(b, "image"),
			Push:          boolVal(b, "push"),
			OutputDir:     str(b, "outputDir"),
			BuildArgs:     stringMap(b, "buildArgs"),
			CacheFrom:     str(b, "cacheFrom"),
			CacheInline:   boolVal(b, "cacheInline"),
		}
		if b.get("tags") != nil {
			ib.Tags = stringList(b, "tags")
		}
		e.ImageBuild = &ib
	}
	return checkEntry(e)
}

// decodeRepository is a lease entry's repository: absent is none, and so is
// one this version cannot read; it never makes the estate malformed.
func decodeRepository(o *object) *LeaseRepository {
	r, ok := o.get("repository").(*object)
	if !ok {
		return nil
	}
	p, ok1 := r.get("projectId").(string)
	n, ok2 := r.get("name").(string)
	if !ok1 || !ok2 {
		return nil
	}
	repo := LeaseRepository{ProjectID: p, Name: n}
	if !readableRepository(repo) {
		return nil
	}
	return &repo
}

func decodeSpec(o *object) LeaseSpec {
	image := str(o, "image")
	if image == nil || isBlank(*image) {
		refuse("spec.image is missing")
	}
	s := LeaseSpec{Image: *image}
	if l := obj(o, "limits"); l != nil {
		s.Limits = Limits{
			Memory:      str(l, "memory"),
			MemorySwap:  str(l, "memorySwap"),
			PidsLimit:   long(l, "pidsLimit"),
			CPUs:        str(l, "cpus"),
			OOMScoreAdj: integer(l, "oomScoreAdj"),
		}
	}
	// qits-3510: absent is none; a value this version does not know is a refusal, never ignored.
	if mp := str(o, "mountPolicy"); mp != nil {
		policy := MountPolicy(*mp)
		if !known(policy, mountPolicies) {
			refuse("unknown spec.mountPolicy: %s", *mp)
		}
		s.MountPolicy = &policy
	}
	s.Env = stringMap(o, "env")
	s.User = str(o, "user")
	if o.get("requires") != nil {
		s.Requires = stringList(o, "requires")
	}
	// qits-4739: absent is none. checkSpec refuses a blank or malformed one: read as none, it would
	// show the container every project's session files.
	s.Project = str(o, "project")
	return s
}

func decodeExec(o *object) Frame {
	e := Exec{
		RequestID:  uuid(o, "requestId"),
		Op:         constant(o, "op", execOps),
		LeaseID:    required(o, "leaseId"),
		ExecID:     str(o, "execId"),
		Argv:       stringListOrNil(o, "argv"),
		Env:        stringMap(o, "env"),
		Workdir:    str(o, "workdir"),
		Offset:     long(o, "offset"),
		WorkVolume: str(o, "workVolume"),
		SecretEnv:  boolPtr(o, "secretEnv"),
		ExecIDs:    stringListOrNil(o, "execIds"),
	}
	switch v := o.get("secretFiles").(type) {
	case nil:
	case bool:
		e.SecretFiles = v
	default:
		refuse("unknown secretFiles: %s", javaToString(v))
	}
	return checkExec(e)
}

func decodeInventory(o *object) Frame {
	inv := Inventory{}
	for _, l := range objects(o, "leases") {
		r := LeaseReport{
			LeaseID:               required(l, "leaseId"),
			State:                 constant(l, "state", leaseStates),
			SpecHash:              str(l, "specHash"),
			ExitCode:              integer(l, "exitCode"),
			Detail:                str(l, "detail"),
			OOMKills:              long(l, "oomKills"),
			OOMEvents:             long(l, "oomEvents"),
			MemoryPeakBytes:       long(l, "memoryPeakBytes"),
			OOMKilled:             boolPtr(l, "oomKilled"),
			Resolvers:             stringList(l, "resolvers"),
			ResolversStale:        boolVal(l, "resolversStale"),
			MemoryLimitBytes:      long(l, "memoryLimitBytes"),
			Digest:                str(l, "digest"),
			MemoryLimitGeneration: long(l, "memoryLimitGeneration"),
		}
		inv.Leases = append(inv.Leases, checkReport(r))
	}
	if inv.Leases == nil {
		inv.Leases = []LeaseReport{}
	}
	inv.Volumes = requiredStrings(o, "volumes")
	// The node: absent, null or not an object reads as none.
	if n, ok := o.get("node").(*object); ok {
		inv.Node = &NodeMemory{
			NodeOOMKills:             long(n, "nodeOomKills"),
			KernelOOMKills:           long(n, "kernelOomKills"),
			MemoryMaxBytes:           long(n, "memoryMaxBytes"),
			MemoryTotalBytes:         long(n, "memoryTotalBytes"),
			BuilderMemoryBytes:       long(n, "builderMemoryBytes"),
			BuilderConcurrentBuilds:  integer(n, "builderConcurrentBuilds"),
			MemoryAvailableBytes:     long(n, "memoryAvailableBytes"),
			SwapTotalBytes:           long(n, "swapTotalBytes"),
			SwapFreeBytes:            long(n, "swapFreeBytes"),
			MemoryPressureFullAvg300: double(n, "memoryPressureFullAvg300"),
			CPUCount:                 integer(n, "cpuCount"),
			CPULoad1:                 double(n, "cpuLoad1"),
			CPUPressureSomeAvg10:     double(n, "cpuPressureSomeAvg10"),
			IOPressureFullAvg60:      double(n, "ioPressureFullAvg60"),
		}
	}
	return inv
}

func decodeHealthChecked(o *object) Frame {
	h := HealthChecked{
		OK:        boolVal(o, "ok"),
		Detail:    str(o, "detail"),
		RequestID: str(o, "requestId"),
	}
	if o.get("checks") != nil {
		for _, c := range objects(o, "checks") {
			r := CheckResult{Name: str(c, "name"), OK: boolVal(c, "ok"), Detail: str(c, "detail"), Data: map[string]any{}}
			if d := obj(c, "data"); d != nil {
				r.Data = plain(d).(map[string]any)
			}
			h.Checks = append(h.Checks, r)
		}
	}
	return h
}

func decodeExecResult(o *object) Frame {
	r := ExecResult{
		RequestID: uuid(o, "requestId"),
		Status:    constant(o, "status", dockerStatuses),
		Detail:    str(o, "detail"),
		Offset:    long(o, "offset"),
		More:      boolVal(o, "more"),
		Execs:     []ExecReport{},
	}
	if t := str(o, "text"); t != nil {
		r.Text = *t
	}
	if o.get("execs") != nil {
		for _, e := range objects(o, "execs") {
			rep := ExecReport{
				ExecID:    required(e, "execId"),
				State:     constant(e, "state", execStates),
				ExitCode:  integer(e, "exitCode"),
				OOMKilled: boolPtr(e, "oomKilled"),
				Detail:    str(e, "detail"),
			}
			r.Execs = append(r.Execs, rep)
		}
	}
	return r
}

func presenceFromWire(s *string) LoginPresence {
	if s != nil && known(LoginPresence(*s), loginPresences) {
		return LoginPresence(*s)
	}
	return LoginUnknown
}
