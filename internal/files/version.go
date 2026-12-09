package files

import (
	"crypto/sha256"
	"encoding/hex"
)

// Version returns the edit_version for file content: the hex SHA-256
// of the exact bytes (design doc section 2.1). The same hash is used
// for the write optimistic lock (if_version).
func Version(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}
