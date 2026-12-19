package protocol_test

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	sdk "github.com/dtelecom/server-sdk-go"
	"github.com/gorilla/websocket"
	"google.golang.org/protobuf/encoding/protowire"
)

// Wrap the original bytes instead of using the consumer's potentially
// incompatible type definitions to generate the test input.
func message(field protowire.Number, body []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(nil, field, protowire.BytesType), body)
}

func TestSignalJoin(t *testing.T) {
	var f struct{ Room, Participant fixture }
	if err := json.Unmarshal(wire, &f); err != nil {
		t.Fatal(err)
	}
	room, err := hex.DecodeString(f.Room.Hex)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := hex.DecodeString(f.Participant.Hex)
	if err != nil {
		t.Fatal(err)
	}
	fork := os.Getenv("PROTOCOL_PROFILE") == "dtelecom"
	for _, test := range []struct {
		name     string
		kind     int
		data     []byte
		rejected bool
	}{
		{"binary", websocket.BinaryMessage, message(1, append(message(1, room), message(2, peer)...)), false},
		{"text", websocket.TextMessage, []byte(`{"join":{"room":{"sid":"RM1","key":"room"},"participant":{"sid":"PA1","identity":"bob","relayed":true}}}`), !fork},
		{"text extension", websocket.TextMessage, []byte(`{"join":{"participant":{"rttMs":42}}}`), true},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer supplied" {
					t.Error("supplied token changed")
				}
				upgrader := websocket.Upgrader{}
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				if err := conn.WriteMessage(test.kind, test.data); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			c := sdk.NewSignalClient()
			defer c.Close()
			join, err := c.Join(server.URL, "supplied", &sdk.ConnectParams{})
			if test.rejected {
				// Strict protojson rejects extensions outside the linked schema.
				if err == nil || !strings.Contains(err.Error(), "unknown field") {
					t.Fatalf("expected unknown field error, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if join.GetRoom().GetSid() != f.Room.SID || join.GetParticipant().GetIdentity() != f.Participant.Identity {
				t.Fatal("ordinary join fields changed")
			}
			var key, relayed any
			if fork {
				key, relayed = f.Room.Key, f.Participant.Relayed
			}
			checkField(t, join.Room, 11, "key", key)
			checkField(t, join.Participant, 14, "relayed", relayed)
		})
	}
}
