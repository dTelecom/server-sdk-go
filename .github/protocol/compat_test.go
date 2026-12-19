// The same test runs inside the checkout and each independent consumer module.
package protocol_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/mr-tron/base58"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

//go:embed wire.json
var wire []byte

type fixture struct {
	Hex, SID, Key, Identity string
	Relayed                 bool
	RttMs                   uint32
}

func decode(t *testing.T, data fixture, msg proto.Message) {
	t.Helper()
	raw, err := hex.DecodeString(data.Hex)
	if err != nil || len(raw) == 0 {
		t.Fatal("missing or malformed fixture")
	}
	if err := proto.Unmarshal(raw, msg); err != nil {
		t.Fatal(err)
	}
	// Preserve unrecognized extension fields as well as decoded fields.
	encoded, err := proto.Marshal(msg)
	if err != nil || !bytes.Equal(encoded, raw) {
		t.Fatalf("wire round-trip changed %x into %x (%v)", raw, encoded, err)
	}
}

func checkField(t *testing.T, msg proto.Message, number protoreflect.FieldNumber, name protoreflect.Name, want any) {
	t.Helper()
	m := msg.ProtoReflect()
	field := m.Descriptor().Fields().ByNumber(number)
	if want == nil {
		if field != nil {
			t.Fatalf("unexpected interpretation of tag %d as %s", number, field.FullName())
		}
		return
	}
	if field == nil || field.Name() != name || m.Get(field).Interface() != want {
		t.Fatalf("expected tag %d to mean %s=%v in %v", number, name, want, msg)
	}
}

func TestProtocolWire(t *testing.T) {
	var f struct{ Room, Participant, Local fixture }
	if err := json.Unmarshal(wire, &f); err != nil {
		t.Fatal(err)
	}
	if f.Room.Key == "" || !f.Participant.Relayed || f.Participant.RttMs == 0 || f.Local.Relayed || f.Local.RttMs != 0 {
		t.Fatal("expected fork fields and a local participant control")
	}
	fork := os.Getenv("PROTOCOL_PROFILE") == "dtelecom"
	var room livekit.Room
	decode(t, f.Room, &room)
	if room.Sid != f.Room.SID {
		t.Fatal("room sid mismatch")
	}
	var key any
	if fork {
		key = f.Room.Key
	}
	checkField(t, &room, 11, "key", key)
	for _, item := range []fixture{f.Participant, f.Local} {
		var p livekit.ParticipantInfo
		decode(t, item, &p)
		if p.Sid != item.SID || p.Identity != item.Identity {
			t.Fatal("participant identity mismatch")
		}
		var relayed any
		if fork {
			relayed = item.Relayed
		}
		checkField(t, &p, 14, "relayed", relayed)
		// Tag 15 was added in dTelecom v1.0.23. The pinned v1.0.22 preserves it as unknown.
		checkField(t, &p, 15, "rtt_ms", nil)
	}
	if fork {
		t.Log("dTelecom key and relayed decoded, rtt_ms preserved as unknown")
	} else {
		t.Log("default consumer leaves key, relayed and rtt_ms unknown")
	}
}

// This models a consumer importing protocol/auth directly. SDK signing routes
// have separate tests in local_signing_test.go and reject an incompatible signer.
func TestDirectProtocolSigner(t *testing.T) {
	// Disposable offline key. Cloud-issued tokens use a separate HTTP path.
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	secret := base58.Encode(priv)
	key := base58.Encode(pub)
	token, err := auth.NewAccessToken(key, secret).SetIdentity("offline").
		AddGrant(&auth.VideoGrant{RoomJoin: true, Room: "room"}).ToJWT()
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatal("invalid token shape")
	}
	var head struct{ Alg string }
	header, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || json.Unmarshal(header, &head) != nil {
		t.Fatal("invalid token header")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatal(err)
	}
	data := []byte(parts[0] + "." + parts[1])
	switch os.Getenv("PROTOCOL_PROFILE") {
	case "dtelecom":
		if head.Alg != "EdDSA" || !ed25519.Verify(pub, data, sig) {
			t.Fatal("expected local EdDSA signing")
		}
		verifier, err := auth.ParseAPIToken(token)
		if err != nil || verifier.APIKey() != key {
			t.Fatal("wrong issuer")
		}
		claims, err := verifier.Verify(key)
		if err != nil || claims.Identity != "offline" || claims.Video == nil || !claims.Video.RoomJoin || claims.Video.Room != "room" {
			t.Fatal("invalid dTelecom claims")
		}
	case "default":
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(data)
		if head.Alg != "HS256" || !hmac.Equal(mac.Sum(nil), sig) {
			t.Fatal("default consumer signing behavior changed")
		}
	default:
		t.Fatal("run via scripts/check-protocol.sh")
	}
	t.Logf("verified direct protocol signature using %s", head.Alg)
}
