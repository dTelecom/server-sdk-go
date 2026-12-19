package lksdk

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"strings"
	"sync"

	"github.com/livekit/protocol/auth"
	"github.com/mr-tron/base58"
)

// ErrIncompatibleProtocol indicates that the linked token signer is incompatible
// with dTelecom. Cloud-issued tokens do not require local signing.
var ErrIncompatibleProtocol = errors.New("dTelecom local signing unavailable: check the protocol replacement in the main module with go run github.com/dtelecom/server-sdk-go/cmd/check-protocol")

var (
	signingOnce sync.Once
	signingErr  error
)

// CheckLocalSigning tests the linked signer once with a disposable key pair.
// It does not read application credentials or make network requests. Use the
// check-protocol command to also check the resolved module and wire fields.
func CheckLocalSigning() error {
	signingOnce.Do(func() {
		signingErr = probeLocalSigning()
	})
	return signingErr
}

func probeLocalSigning() error {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		return err
	}
	key := base58.Encode(pub)
	token, err := auth.NewAccessToken(key, base58.Encode(priv)).SetIdentity("probe").ToJWT()
	if err != nil {
		return ErrIncompatibleProtocol
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ErrIncompatibleProtocol
	}
	// Verify only the disposable signature here. Protocol parser and claim
	// checks belong in the compatibility tests.
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]), sig) {
		return ErrIncompatibleProtocol
	}
	return nil
}
