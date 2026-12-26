package cbz

import (
	"cmp"
	"strings"
	"unicode"
)

// Compare alternating text and decimal runs as in the original packer.
// Comparing significant lengths first avoids integer overflow.
func Natural(a, b string) int {
	for {
		i, j := strings.IndexFunc(a, unicode.IsDigit), strings.IndexFunc(b, unicode.IsDigit)
		if i < 0 {
			i = len(a)
		}
		if j < 0 {
			j = len(b)
		}
		if c := cmp.Compare(a[:i], b[:j]); c != 0 {
			return c
		}
		a, b = a[i:], b[j:]
		if a == "" || b == "" {
			return cmp.Compare(a, b)
		}
		x, y := strings.TrimLeftFunc(a, unicode.IsDigit), strings.TrimLeftFunc(b, unicode.IsDigit)
		m, n := decimal(a[:len(a)-len(x)]), decimal(b[:len(b)-len(y)])
		if c := cmp.Or(cmp.Compare(len(m), len(n)), cmp.Compare(m, n)); c != 0 {
			return c
		}
		a, b = x, y
	}
}

func decimal(digits string) string {
	return strings.TrimLeft(ASCIIDigits(digits), "0")
}
