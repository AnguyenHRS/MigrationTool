package license

import (
	"crypto/ed25519"
	"encoding/hex"
)

// publicKeyHex is the generator's public key (licgen keygen, phase 30b). Only the public half
// is here: it checks codes but cannot make them. Empty = no code is accepted.
const publicKeyHex = "00d7293c4b7a2b3b1b7d76960ed47fb30c8597f8929769c0ccd0df5de35527ca"

// BuiltInKeyHex is the public key this build checks codes with ("" = none), so the generator
// can tell whether its key matches the app's.
func BuiltInKeyHex() string { return publicKeyHex }

func builtInKey() ed25519.PublicKey {
	b, err := hex.DecodeString(publicKeyHex)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil
	}
	return ed25519.PublicKey(b)
}
