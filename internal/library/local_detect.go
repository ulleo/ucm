package library

import (
	"cmp"
	"path"
	"regexp"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/local"
)

const localRange = `\d+(?:\.\d+)?(?:\s*[-~]\s*\d+(?:\.\d+)?)?`

var (
	localVolume   = regexp.MustCompile(`(?i)^(.*?)\s*Vol(?:ume)?\.?\s*([0-9]+)$`)
	localChapter  = regexp.MustCompile(`(?i)^(.*?)(Ch(?:apter)?\.?|#|SP\.?|特典)\s*(` + localRange + `)(?:[章节話话]|\s|$)`)
	localOrdinal  = regexp.MustCompile(`^(.*?)(第)\s*(` + localRange + `)\s*(?:[章节話话]|$)`)
	localNumber   = regexp.MustCompile(`^` + localRange + `$`)
	dateOrVersion = regexp.MustCompile(`(?i)(?:^|[\s\p{P}])(?:` +
		`(?:19|20)\d{2}(?:[./年 -]?\d{1,2}){0,2}(?:\D|$)|(?:\d{1,2}[./ -]){2}(?:19|20)\d{2}(?:\D|$)|` +
		`\d{1,2}\s*月\s*\d{1,2}\s*日|(?:v(?:er(?:sion)?)?\.?|版本|\p{Han}*版)\s*\d|` +
		`\d+\.\d+\.\d+|(?:第\s*)?\d+(?:\.\d+)?\s*版)`)
)

type localEpisode struct {
	name, volume, chapter string
	special               bool
}

func localTitle(title string) localEpisode {
	title = strings.TrimSpace(punctuation.Replace(strings.ReplaceAll(title, "_", " ")))
	var e localEpisode
	// An explicit chapter can coexist with an edition or publication date.
	m := localChapter.FindStringSubmatch(title)
	if m == nil {
		m = localOrdinal.FindStringSubmatch(title)
	}
	if m != nil {
		e.name, e.chapter = strings.TrimSpace(m[1]), m[3]
		e.special = strings.HasPrefix(strings.ToUpper(m[2]), "SP") || m[2] == "特典"
	} else if dateOrVersion.MatchString(cbz.ASCIIDigits(strings.Join(strings.Fields(title), " "))) {
		e.name = title
	} else if localNumber.MatchString(title) {
		e.chapter = title
	} else if localVolume.MatchString(title) {
		e.name = title
	} else {
		e.name, e.chapter = detectChapter(title)
	}
	if m := localVolume.FindStringSubmatch(e.name); m != nil {
		e.name, e.volume = strings.TrimSpace(m[1]), m[2]
	}
	return e
}

func localChapterNumber(value string) string {
	if !localNumber.MatchString(value) {
		return value
	}
	parts := strings.Split(strings.ReplaceAll(value, "~", "-"), "-")
	for i, part := range parts {
		integer, fraction, _ := strings.Cut(strings.TrimSpace(part), ".")
		parts[i] = cmp.Or(strings.TrimLeft(integer, "0"), "0")
		if fraction = strings.TrimRight(fraction, "0"); fraction != "" {
			parts[i] += "." + fraction
		}
	}
	return strings.Join(parts, "-")
}

func (book *DetectedMember) detectLocal(r local.Record) {
	m := r.Metadata
	file := path.Base(r.Path)
	if file == "." {
		file = ""
	}
	if r.Kind == "zip" {
		file = strings.TrimSuffix(file, path.Ext(file))
	}
	title := localTitle(book.Title)
	source := localTitle(file)
	parent := path.Base(path.Dir(r.Path))
	if parent == "." {
		parent = ""
	}
	// Standalone ComicInfo often repeats Title as Series and defaults Volume
	// to 1. Only use that 1 for a whole book in an independently named series.
	volume := localChapterNumber(strings.TrimSpace(m.Volume))
	if volume == "1" && strings.TrimSpace(m.Number) == "" {
		if seriesKey(m.Series) == seriesKey(m.Title) {
			m.Series = ""
		}
		if strings.TrimSpace(m.Series) == "" || title.chapter != "" || source.chapter != "" {
			volume = ""
		}
	}
	name := strings.TrimSpace(m.Series)
	if name == "" {
		if title.chapter == "" && title.volume == "" && (source.chapter != "" || source.volume != "") {
			name = cmp.Or(source.name, parent, title.name)
		} else {
			name = cmp.Or(title.name, source.name, parent)
		}
	}
	number := localTitle(m.Number)
	chapter := cmp.Or(number.chapter, title.chapter, source.chapter)
	if !localNumber.MatchString(volume) || dateOrVersion.MatchString(volume) {
		volume = localChapterNumber(cmp.Or(title.volume, source.volume))
	}
	if volume != "" {
		if match := localVolume.FindStringSubmatch(name); match != nil && localChapterNumber(match[2]) == volume {
			name = strings.TrimSpace(match[1])
		}
		if chapter == "" {
			chapter = volume
		} else {
			if len(volume) == 1 {
				volume = "0" + volume
			}
			name += " Vol." + volume
		}
	}
	// A title alone, even a prefix of an existing series, is not evidence
	// that this is a chapter.
	if chapter != "" || strings.TrimSpace(m.Series) != "" {
		book.seriesName = name
	}
	book.Chapter = localChapterNumber(chapter)
	// The path may identify a special, but an original range or fractional
	// chapter must remain a regular number to survive packing.
	special := number.special || title.special || title.chapter == "" && source.special
	book.IsSpecial = special && cbz.ChapterLabel(book.Chapter, true) != ""
}
