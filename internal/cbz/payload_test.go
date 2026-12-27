package cbz_test

import (
	"crypto/sha256"
	"io"
	"testing"

	"github.com/ulleo/ucm/internal/cbz"
)

func TestPayloadInterleavesStreamsAndDigests(t *testing.T) {
	var p cbz.Payload
	if got := p.Fingerprint(); got != "" {
		t.Fatalf("empty payload: %q", got)
	}
	entries := []struct{ name, data string }{
		{"1.jpg", "first"}, {"2.png", ""}, {"10.webp", "last"},
	}
	const want = "1b547e434874d1ed6529a71929b6ef2b3f8fbc61714d7e7ab95bc2c87b34487d"
	// Reuse the same Payload across all combinations, including empty
	// streamed files for which Entry is never followed by a Write.
	for mask := range 1 << len(entries) {
		for i, entry := range entries {
			if mask&(1<<i) != 0 {
				p.AddDigest(entry.name, sha256.Sum256([]byte(entry.data)))
				continue
			}
			w := p.Entry(entry.name)
			if entry.data != "" {
				if _, err := io.WriteString(w, entry.data); err != nil {
					t.Fatal(err)
				}
			}
		}
		if got := p.Fingerprint(); got != want {
			t.Fatalf("digest mask %03b: %s", mask, got)
		}
		if got := p.Fingerprint(); got != "" {
			t.Fatalf("after reset: %q", got)
		}
	}
}
