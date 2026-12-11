// Package observerprofile holds the canonical observer-profile/v1 documents:
// the operation manifest served at GET /aquarium/v1/operations and the JSON
// Schema contract whose digest Describe reports. build/release.sh copies both
// files into the archive under observer/.
package observerprofile

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
)

// Operations is the aquarium.operation-manifest/v1 document, served byte for byte.
//
//go:embed operations.json
var Operations []byte

// Contract is the single-file JSON Schema 2020-12 contract of the remote reads.
//
//go:embed haepari-observer.schema.json
var Contract []byte

// Digest returns "sha256:" and the lowercase hex sha256 of b.
func Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}
