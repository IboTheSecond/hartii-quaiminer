package blake2b_test

import (
	"bytes"
	"testing"

	"github.com/dominant-strategies/go-quai/crypto/blake2b"
	reference "golang.org/x/crypto/blake2b"
)

// Compare the implementation selected on each CI runner with the reference
// already in go.mod, including messages on either side of a block boundary.
func TestPlatformChecksums(t *testing.T) {
	for _, size := range []int{0, 1, 127, 128, 129, 256, 511} {
		message := bytes.Repeat([]byte{0x61}, size)
		if blake2b.Sum256(message) != reference.Sum256(message) {
			t.Errorf("Sum256 mismatch for %d bytes", size)
		}
		if blake2b.Sum384(message) != reference.Sum384(message) {
			t.Errorf("Sum384 mismatch for %d bytes", size)
		}
		if blake2b.Sum512(message) != reference.Sum512(message) {
			t.Errorf("Sum512 mismatch for %d bytes", size)
		}
	}
}
