package license

import (
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"strings"
)

// MachineCode is the code of this PC that a licence names: a hash of the operating system's
// machine ID, so the ID itself is never sent to the licence issuer.
func MachineCode() (string, error) {
	id, err := machineID()
	if err != nil {
		return "", err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return "", errors.New("this PC has no machine ID")
	}
	return machineCodeFrom(id), nil
}

// machineCodeFrom: 80 bits of SHA-256 as 16 base32 letters in groups of 4.
func machineCodeFrom(id string) string {
	sum := sha256.Sum256([]byte("v5oc-machine:" + strings.ToLower(id)))
	s := base32.StdEncoding.EncodeToString(sum[:10])
	return s[0:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:16]
}
