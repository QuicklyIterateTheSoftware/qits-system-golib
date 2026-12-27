package protocol_test

import (
	"bytes"
	"testing"

	"qits.wohlben.eu/qits-system-golib/protocol"
	"qits.wohlben.eu/qits-system-golib/protocol/goldenframes"
)

// TestEveryGoldenFrameDecodesAndReEncodesByteForByte holds the codec to the
// golden frames: every one decodes into its typed frame and encodes back to
// exactly the same bytes.
func TestEveryGoldenFrameDecodesAndReEncodesByteForByte(t *testing.T) {
	names := goldenframes.Names()
	if len(names) == 0 {
		t.Fatal("no golden frames embedded")
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			golden, err := goldenframes.Frame(name)
			if err != nil {
				t.Fatal(err)
			}
			frame, err := protocol.Decode(golden)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			got, err := protocol.Encode(frame)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			if want := bytes.TrimSuffix(golden, []byte("\n")); !bytes.Equal(got, want) {
				t.Errorf("re-encoded\n got %s\nwant %s", got, want)
			}
		})
	}
}

// TestTheGoldensCoverEveryFrameTypeDockerOpAndSlotType keeps the goldens whole:
// a frame, docker op, slot type or sign-in state added without a golden fails here.
func TestTheGoldensCoverEveryFrameTypeDockerOpAndSlotType(t *testing.T) {
	types := map[string]bool{}
	for _, typ := range []string{
		protocol.TypeHello, protocol.TypeReserve, protocol.TypeHeartbeat, protocol.TypeAck,
		protocol.TypeBacklog, protocol.TypeNothing, protocol.TypeUpgrade, protocol.TypeRetire,
		protocol.TypeQuarantined, protocol.TypeReinstated, protocol.TypeEstate, protocol.TypeProbeLogin,
		protocol.TypeHealthCheck, protocol.TypeSignIn, protocol.TypeSignInCode, protocol.TypeSignInCancel,
		protocol.TypeDocker, protocol.TypeExec, protocol.TypeInventory, protocol.TypeLoginState,
		protocol.TypeHealthChecked, protocol.TypeSignInProgress, protocol.TypeDockerResult,
		protocol.TypeExecResult, protocol.TypeExecExited, protocol.TypeUsage, protocol.TypeUpgradeReady,
		protocol.TypeImageBuild, protocol.TypeImageBuildResult,
	} {
		types[typ] = false
	}
	ops := map[protocol.DockerOp]bool{}
	for _, op := range protocol.DockerOps() {
		ops[op] = false
	}
	slots := map[protocol.SlotType]bool{}
	for _, s := range protocol.SlotTypes() {
		slots[s] = false
	}
	signIns := map[protocol.SignInState]bool{}
	for _, s := range protocol.SignInStates() {
		signIns[s] = false
	}
	for _, name := range goldenframes.Names() {
		golden, _ := goldenframes.Frame(name)
		frame, err := protocol.Decode(golden)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		types[frame.FrameType()] = true
		switch f := frame.(type) {
		case protocol.Docker:
			ops[f.Op] = true
		case protocol.Estate:
			for _, l := range f.Leases {
				slots[l.SlotType] = true
			}
		case protocol.SignInProgress:
			signIns[f.State] = true
		}
	}
	for typ, seen := range types {
		if !seen {
			t.Errorf("no golden frame of type %q", typ)
		}
	}
	for op, seen := range ops {
		if !seen {
			t.Errorf("no golden docker frame with op %s", op)
		}
	}
	for s, seen := range slots {
		if !seen {
			t.Errorf("no golden estate lease of slot type %s", s)
		}
	}
	for s, seen := range signIns {
		if !seen {
			t.Errorf("no golden signInProgress frame with state %s", s)
		}
	}
}

// TestTypedFramesEncodeToTheirGoldens builds frames from Go values, as a Go
// runner or qits-system would, and holds them to the Java spelling.
func TestTypedFramesEncodeToTheirGoldens(t *testing.T) {
	const r1 = "6F1E2D3C-4B5A-4968-8776-655443322110" // upper case: written canonical
	const ws = "registry.qits.example/qits/workspace:2026.1222.33227"
	cases := map[string]protocol.Frame{
		"estate-host-cleanup-node-with-purges": protocol.Estate{
			Purges:      []string{"qits-system-runner-work-ws-42-7b0e1c2d", "qits-workspaces-runner-ws-42-1a2b3c4d"},
			WarmImages:  []string{ws},
			WorkVolumes: []string{"ws-7"},
			HostCleanup: protocol.Ptr(protocol.HostCleanupNode),
		},
		"estate-empty": protocol.Estate{},
		"docker-gc-images": protocol.Docker{
			RequestID: r1,
			Op:        protocol.DockerGCImages,
			GC: protocol.Ptr(`{"dryRun":false,"minAge":"PT2H","keep":["` + ws + `"],` +
				`"keepPrefixes":["registry.qits.example/qits/build-images/"]}`),
		},
		"docker-gc-without-request": protocol.Docker{RequestID: r1, Op: protocol.DockerGCVolumes},
		"sign-in-progress-expired": protocol.SignInProgress{
			SignInID: "0b9c7a3e-5d1f-4e2a-9b8c-7d6e5f4a3b2c",
			Harness:  protocol.Ptr("claude"),
			State:    protocol.SignInExpired,
			Detail:   protocol.Ptr("nobody finished the sign-in in time"),
		},
		"sign-in-renew": protocol.SignIn{
			SignInID: "0b9c7a3e-5d1f-4e2a-9b8c-7d6e5f4a3b2c",
			Harness:  "claude",
			Renew:    true,
		},
		"ack-draining": protocol.Ack{
			CapabilityVersion: protocol.CapabilityVersion,
			SlotImages: protocol.SlotImages{
				Workspace: protocol.Ptr("registry.qits.example/qits/workspace"),
			},
			NodeMirror:    &protocol.NodeMirror{},
			AdoptedLeases: []string{},
		},
		"upgrade-ready":                   protocol.UpgradeReady{Version: protocol.Ptr("2026.1222.203357")},
		"retire-deleted":                  protocol.Retire{Reason: protocol.Ptr("target deleted by an operator"), Kind: protocol.RetireDeleted},
		"retire-superseded":               protocol.Retire{Reason: protocol.Ptr("superseded by 2026.1222.40000")},
		"usage-whole-percent":             protocol.Usage{CPUBusyPercent: protocol.Ptr(100.0), CPUCount: protocol.Ptr(8)},
		"health-check-without-request-id": protocol.HealthCheck{},
		"exec-start": protocol.Exec{
			RequestID:   r1,
			Op:          protocol.ExecStart,
			LeaseID:     "0f3c2b1a-9e8d-4c7b-a6f5-e4d3c2b1a098",
			ExecID:      protocol.Ptr("e1"),
			Argv:        []string{"bash", "-c", "./mvnw -B verify"},
			Env:         map[string]string{"QITS_TOKEN": "qits_tok_X", "MAVEN_OPTS": "-Xmx2g"},
			Workdir:     protocol.Ptr("/work/rel-qrels-rr-1"),
			WorkVolume:  protocol.Ptr("rel-qrels-rr-1"),
			SecretEnv:   protocol.Ptr(true),
			SecretFiles: true,
		},
		"image-build-begin": protocol.SharedImageBuild{
			RequestID: r1,
			Op:        protocol.ImageBuildBegin,
			LeaseID:   "0f3c2b1a-9e8d-4c7b-a6f5-e4d3c2b1a098",
			BuildID:   "image-qits-ci-service",
			Image:     protocol.Ptr("qits/qits-ci-service"),
		},
		"image-build-end": protocol.SharedImageBuild{
			RequestID: r1,
			Op:        protocol.ImageBuildEnd,
			LeaseID:   "0f3c2b1a-9e8d-4c7b-a6f5-e4d3c2b1a098",
			BuildID:   "image-qits-ci-service",
		},
		"image-build-result": protocol.ImageBuildResult{
			RequestID: r1, Status: protocol.StatusOK, Address: protocol.Ptr("tcp://qits-system-runner-buildkit:1234"),
		},
		"image-build-result-no-address": protocol.ImageBuildResult{
			RequestID: r1, Status: protocol.StatusOK, Detail: protocol.Ptr("the shared builder did not start"),
		},
		"image-build-result-refused": protocol.ImageBuildResult{
			RequestID: r1, Status: protocol.StatusRefused, Detail: protocol.Ptr("the node's disk is short"),
		},
		"docker-result-refused": protocol.DockerResult{RequestID: r1, Status: protocol.StatusRefused},
		"estate-lease-ended": protocol.Estate{
			Leases: []protocol.LeaseEntry{{
				LeaseID: "5ca0e7e9-7dd8-4128-bbdd-58aa40d9b397", SlotType: protocol.SlotWorkspace,
				Desired: protocol.DesiredEnded, WorkVolume: protocol.Ptr("ws-7"),
				Memory: protocol.Ptr("  "), // blank is none, as the Java record keeps it
			}},
			HostCleanup: protocol.Ptr(protocol.HostCleanupOwn),
		},
	}
	for name, frame := range cases {
		t.Run(name, func(t *testing.T) {
			golden, err := goldenframes.Frame(name)
			if err != nil {
				t.Fatal(err)
			}
			got, err := protocol.Encode(frame)
			if err != nil {
				t.Fatal(err)
			}
			if want := bytes.TrimSuffix(golden, []byte("\n")); !bytes.Equal(got, want) {
				t.Errorf("encoded\n got %s\nwant %s", got, want)
			}
		})
	}
}
