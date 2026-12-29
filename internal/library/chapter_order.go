package library

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
	"golang.org/x/text/unicode/norm"
)

// Kavita v0.9.2, ParseScannedFiles.UpdateSortOrder. Calculate the complete
// series before selecting a folder, a cover or a page of results.
type chapterKey struct {
	group        int
	specialIndex string
	text         string
	base         float32
	suffix       bool
}

const (
	wholeVolume = iota // UCM writes Volume 1 for an unnumbered regular book.
	looseChapter
	specialVolume
)

var leadingChapter = regexp.MustCompile(`^\d+(?:\.\d+)?`)

// InvariantCulture accepts comma grouping, unlike Go's underscores and hex.
var invariantNumber = regexp.MustCompile(`^[+-]?(?:[0-9][0-9,]*(?:\.[0-9]*)?|\.[0-9]+)(?:[Ee][+-]?[0-9]+)?$`)
var specialMarker = regexp.MustCompile(`(?i)SP(\d+)`)

func newChapterKey(number string, special bool, name string) chapterKey {
	label := cbz.ChapterLabel(number, special)
	if special {
		return specialKey(cbz.SpecialStem(label, name), label)
	}
	// Kavita also checks the filename. UCM uses the title for an
	// unnumbered volume and the chapter label for numbered books.
	stem := cmp.Or(label, name)
	if specialMarker.MatchString(normalizedNumber(stem)) {
		return specialKey(cbz.SpecialStem("", stem), "")
	}
	// CleanComicInfo replaces decimal commas in Number, not in Volume.
	return regularNumberKey(strings.ReplaceAll(normalizedNumber(label), ",", "."))
}

func specialKey(stem, label string) chapterKey {
	var index string
	if m := specialMarker.FindStringSubmatch(normalizedNumber(stem)); m != nil {
		index = strings.TrimLeft(m[1], "0")
	}
	// Keep explicit SP00 ties stable even in an otherwise unnumbered
	// volume. Do not round integer SP indices to single precision.
	return chapterKey{group: specialVolume, specialIndex: index, text: strings.ToLower(cmp.Or(label, stem))}
}

func normalizedNumber(label string) string {
	return cbz.ASCIIDigits(norm.NFKC.String(label))
}

func regularNumberKey(label string) chapterKey {
	if label == "" {
		return chapterKey{group: wholeVolume}
	}
	k := chapterKey{group: looseChapter, text: strings.ToUpper(label), base: math.MaxFloat32}
	if localNumber.MatchString(label) {
		left, right, hasRange := strings.Cut(strings.ReplaceAll(label, "~", "-"), "-")
		k.base, _ = chapterFloat(strings.TrimSpace(left))
		if hasRange {
			end, _ := chapterFloat(strings.TrimSpace(right))
			k.base = min(k.base, end)
		}
	} else if v, ok := chapterFloat(label); ok {
		k.base = v
	} else if v, ok := chapterFloat(leadingChapter.FindString(label)); ok {
		k.base, k.suffix = v, true
	}
	return k
}

func chapterFloat(text string) (float32, bool) {
	// NumberStyles.Any also permits parentheses for a negative value.
	if strings.HasPrefix(text, "(") && strings.HasSuffix(text, ")") {
		text = "-" + strings.TrimSpace(text[1:len(text)-1])
	}
	if invariantNumber.MatchString(text) {
		v, err := strconv.ParseFloat(strings.ReplaceAll(text, ",", ""), 32)
		if err == nil && !math.IsInf(v, 0) && !math.IsNaN(v) {
			return float32(v), true
		}
	}
	return math.MaxFloat32, false
}

func (k chapterKey) firstPass() float32 {
	if k.suffix {
		return k.base + 0.0001
	}
	return k.base
}

// A suffix advances the previous issue by 0.1, so a simple comparison of
// leading numbers would get e.g. 15, 15.HU, 15.05 wrong. Keep equal labels
// tied for UCM's existing tree order in place of remote Kavita chapter IDs.
func chapterRanks(chapters []chapterKey) []int {
	indices := make([]int, len(chapters))
	indexed := false
	for i, k := range chapters {
		indices[i] = i
		indexed = indexed || k.specialIndex != ""
	}
	compareKey := func(i, j int) int {
		a, b := chapters[i], chapters[j]
		if a.group != b.group {
			return cmp.Compare(a.group, b.group)
		}
		if a.group == specialVolume {
			if !indexed {
				return cbz.Natural(a.text, b.text)
			}
			// An indexed special volume uses just SpecialIndex. Preserve
			// the local order among equal indices, including zero.
			return cmp.Or(cmp.Compare(len(a.specialIndex), len(b.specialIndex)), cmp.Compare(a.specialIndex, b.specialIndex))
		}
		return cmp.Or(cmp.Compare(a.firstPass(), b.firstPass()), cmp.Compare(a.text, b.text))
	}
	slices.SortStableFunc(indices, compareKey)
	orders := make([]float32, len(chapters))
	var counter float32
	prev := float32(math.Inf(-1))
	for n, i := range indices {
		k := chapters[i]
		if k.group != looseChapter {
			continue
		}
		same := math.Abs(float64(k.base-prev)) < float64(float32(0.001))
		switch {
		case k.base == math.MaxFloat32:
			counter++
		case same && k.suffix:
			counter += 0.1
		case same:
			counter = k.base + 0.1
		default:
			counter = k.base
		}
		// Kavita advances once per book. Tie identical labels to the first
		// display position without changing the next suffix's counter.
		orders[i] = counter
		if n > 0 && compareKey(i, indices[n-1]) == 0 {
			orders[i] = orders[indices[n-1]]
		}
		prev = k.base
	}
	slices.SortStableFunc(indices, func(i, j int) int {
		return cmp.Or(cmp.Compare(chapters[i].group, chapters[j].group), cmp.Compare(orders[i], orders[j]))
	})
	ranks := make([]int, len(indices))
	for n, i := range indices {
		ranks[i] = n
		if n > 0 && compareKey(i, indices[n-1]) == 0 {
			ranks[i] = ranks[indices[n-1]]
		}
	}
	return ranks
}
