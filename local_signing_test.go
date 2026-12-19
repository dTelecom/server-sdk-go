package lksdk

import (
	"context"
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/mr-tron/base58"
	"github.com/stretchr/testify/require"
)

// These tests run against both dependency graphs from scripts/prepare-consumer.sh.
func TestLocalSigning(t *testing.T) {
	mapped := (&livekit.Room{}).ProtoReflect().Descriptor().Fields().ByName("key") != nil
	pub, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	key, secret := base58.Encode(pub), base58.Encode(priv)
	verify := func(t *testing.T, raw string) *auth.ClaimGrants {
		t.Helper()
		v, err := auth.ParseAPIToken(raw)
		require.NoError(t, err)
		require.Equal(t, key, v.APIKey())
		claims, err := v.Verify(key)
		require.NoError(t, err)
		return claims
	}

	t.Run("builders", func(t *testing.T) {
		client := NewRoomServiceClient("http://localhost", key, secret)
		checked, err := client.CreateTokenChecked()
		if !mapped {
			require.ErrorIs(t, CheckLocalSigning(), ErrIncompatibleProtocol)
			require.ErrorIs(t, err, ErrIncompatibleProtocol)
			require.Nil(t, checked)
			token, err := client.CreateToken().SetIdentity("offline").ToJWT()
			require.ErrorIs(t, err, auth.ErrKeysMissing)
			require.Empty(t, token)
			return
		}
		require.NoError(t, CheckLocalSigning())
		require.NoError(t, err)
		for _, builder := range []*auth.AccessToken{checked, client.CreateToken()} {
			raw, err := builder.SetIdentity("offline").SetName("Display").ToJWT()
			require.NoError(t, err)
			claims := verify(t, raw)
			require.Equal(t, "offline", claims.Identity)
			require.Equal(t, "Display", claims.Name)
		}
	})

	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		call  func(string) error
		grant auth.VideoGrant
	}{
		{"join", func(url string) error {
			_, err := ConnectToRoom([]string{url}, ConnectInfo{
				APIKey: key, APISecret: secret, RoomName: "room", ParticipantIdentity: "alice",
			}, nil)
			return err
		}, auth.VideoGrant{RoomJoin: true, Room: "room"}},
		{"room", func(url string) error {
			_, err := NewRoomServiceClient(url, key, secret).ListParticipants(ctx, &livekit.ListParticipantsRequest{Room: "room"})
			return err
		}, auth.VideoGrant{RoomAdmin: true, Room: "room"}},
		{"ingress", func(url string) error {
			_, err := NewIngressClient(url, key, secret).ListIngress(ctx, &livekit.ListIngressRequest{})
			return err
		}, auth.VideoGrant{IngressAdmin: true}},
		{"egress", func(url string) error {
			_, err := NewEgressClient(url, key, secret).ListEgress(ctx, &livekit.ListEgressRequest{})
			return err
		}, auth.VideoGrant{RoomRecord: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var headers []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				headers = append(headers, r.Header.Get("Authorization"))
				mu.Unlock()
				w.WriteHeader(http.StatusForbidden)
			}))
			defer server.Close()
			err := tc.call(server.URL)
			require.Error(t, err)
			mu.Lock()
			defer mu.Unlock()
			if !mapped {
				require.ErrorIs(t, err, ErrIncompatibleProtocol)
				require.Empty(t, headers, "incompatible signer must not send requests")
				return
			}
			require.Len(t, headers, 1)
			require.True(t, strings.HasPrefix(headers[0], "Bearer "))
			claims := verify(t, strings.TrimPrefix(headers[0], "Bearer "))
			require.Equal(t, &tc.grant, claims.Video)
			if tc.name == "join" {
				require.Equal(t, "alice", claims.Identity)
			}
		})
	}
}
