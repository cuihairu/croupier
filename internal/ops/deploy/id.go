package deploy

import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

// NewDeploymentID generates a deployment ID (time prefix + random segment, short and unique).
func NewDeploymentID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		// Entropy source failure is extremely rare; fall back to a timestamp so IDs stay unique and sortable.
		return "dep-" + time.Now().UTC().Format("20060102150405.000000000")
	}
	return "dep-" + time.Now().UTC().Format("20060102150405") + "-" + hex.EncodeToString(b)
}

// NewPackageID generates a package ID.
func NewPackageID() string {
	return NewDeploymentID()
}
