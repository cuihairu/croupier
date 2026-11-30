package keymanager

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestGroupN_PKCS7PadOverflowGuard covers pkcs7Pad's overflow guard branch:
// with a negative blockSize (blockSize=-16, len(data)=5) padding=-21 and
// totalLen=-16 < len(data), so the defensive return of the original data triggers without huge inputs.
func TestGroupN_PKCS7PadOverflowGuard(t *testing.T) {
	data := []byte{1, 2, 3, 4, 5}
	got := pkcs7Pad(data, -16)
	assert.Equal(t, data, got, "overflow guard must return the original data")
}
