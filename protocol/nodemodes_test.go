package protocol_test

import (
	"strings"
	"testing"

	"qits.wohlben.eu/qits-system-golib/protocol"
)

func TestOnlyAPauseOfTheTunnelHasMinutesAndTheyAreBounded(t *testing.T) {
	const pause = `{"type":"docker","requestId":"` + r1 + `","op":"TUNNEL_PAUSE"`
	for _, text := range []string{
		pause + `}`,
		pause + `,"minutes":null}`,
		pause + `,"minutes":0}`,
		pause + `,"minutes":-1}`,
		pause + `,"minutes":16}`,
		`{"type":"docker","requestId":"` + r1 + `","op":"USE_OFF","minutes":5}`,
		`{"type":"docker","requestId":"` + r1 + `","op":"STOP","name":"x","minutes":5}`,
	} {
		if f, err := protocol.Decode([]byte(text)); err == nil {
			t.Errorf("%s was read as %+v", text, f)
		}
	}
	for _, minutes := range []int{1, protocol.MaxPauseMinutes} {
		if _, err := protocol.Encode(protocol.Docker{RequestID: r1, Op: protocol.DockerTunnelPause, Minutes: &minutes}); err != nil {
			t.Errorf("%d: %v", minutes, err)
		}
	}
	if _, err := protocol.Encode(protocol.Docker{RequestID: r1, Op: protocol.DockerTunnelPause}); err == nil {
		t.Error("a pause without an end was written")
	}
}

func TestNodeModesIsWrittenOnlyWhenTrue(t *testing.T) {
	got, err := protocol.Encode(protocol.Hello{Capabilities: &protocol.Capabilities{}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "nodeModes") || decode(t, string(got)).(protocol.Hello).Capabilities.NodeModes {
		t.Errorf("hello: %s", got)
	}
}

func TestTheModesOfTheNodeNameNoContainer(t *testing.T) {
	for _, op := range protocol.DockerOps() {
		if op.NodeMode() && op.Named() {
			t.Errorf("%s names a container", op)
		}
	}
}
