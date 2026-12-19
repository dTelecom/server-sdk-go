// Command check-protocol verifies the dependencies linked by the calling
// module. Run it without an @version suffix so the consumer's graph applies.
package main

import (
	"fmt"
	"os"
	"runtime/debug"

	sdk "github.com/dtelecom/server-sdk-go"
	"github.com/livekit/protocol/livekit"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const (
	source = "github.com/livekit/protocol"
	target = "github.com/dTelecom/protocol"
)

func checkModule(deps []*debug.Module) error {
	for _, dep := range deps {
		if dep.Path != source {
			continue
		}
		if dep.Version == "v1.5.4" && dep.Replace != nil &&
			dep.Replace.Path == target && dep.Replace.Version == "v1.0.22" {
			return nil
		}
		found := dep.Path + " " + dep.Version
		if dep.Replace != nil {
			found += " => " + dep.Replace.Path + " " + dep.Replace.Version
		}
		return fmt.Errorf("linked %s\nexpected in the consumer go.mod: replace %s v1.5.4 => %s v1.0.22", found, source, target)
	}
	return fmt.Errorf("cannot verify %s in this build", source)
}

func checkWire() error {
	// Decode both representations independently, including the field names
	// and numbers that distinguish dTelecom signaling.
	for _, test := range []struct {
		message proto.Message
		text    string
		wire    []byte
	}{
		{&livekit.Room{}, `{"key":"room"}`, []byte{0x5a, 4, 'r', 'o', 'o', 'm'}},
		{&livekit.ParticipantInfo{}, `{"relayed":true}`, []byte{0x70, 1}},
	} {
		fromBinary := test.message.ProtoReflect().New().Interface()
		if err := proto.Unmarshal(test.wire, fromBinary); err != nil {
			return err
		}
		if err := protojson.Unmarshal([]byte(test.text), test.message); err != nil {
			return err
		}
		if !proto.Equal(fromBinary, test.message) {
			return fmt.Errorf("binary and JSON fields disagree for %T", test.message)
		}
	}
	return nil
}

func main() {
	build, ok := debug.ReadBuildInfo()
	if !ok {
		fmt.Fprintln(os.Stderr, "Go module build information unavailable")
		os.Exit(1)
	}
	if err := checkModule(build.Deps); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := checkWire(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := sdk.CheckLocalSigning(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Verified dTelecom protocol v1.0.22, room key, relay flag and Ed25519 signing")
}
