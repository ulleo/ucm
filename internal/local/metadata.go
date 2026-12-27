package local

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
)

type description struct {
	XMLName                                                         xml.Name `xml:"ComicInfo"`
	IDs                                                             []string `xml:"Gid"`
	Title, Series, Number, Volume, LanguageISO, Web, Summary, Notes string
	Writer, Penciller, Teams, Characters, Tags, Genre               string
}

var localGID = regexp.MustCompile(`^local:[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func ValidGID(gid string) bool { return localGID.MatchString(gid) }

// A local package repeats parts of Tags in unquoted fields such as Writer.
// Require those fields to agree before skipping them. An external Gid alone
// neither identifies a book nor establishes how its tags were formatted.
func (d description) packagedTags() []Tag {
	if len(d.IDs) != 1 || !ValidGID(d.IDs[0]) || d.Tags == "" || d.Penciller != "" {
		return nil
	}
	values, err := cbz.SplitLocalTags(d.Tags)
	if err != nil {
		return nil
	}
	var tags []Tag
	fields := make(map[string][]string)
	for _, raw := range values {
		ns, name, display := cbz.ParseLocalTag(raw)
		if ns == "" || name == "" {
			return nil
		}
		tags = append(tags, Tag{ns, name})
		fields[ns] = append(fields[ns], cbz.FormatTag(ns, name, display))
	}
	if d.Writer != strings.Join(append(fields["artist"], fields["cosplayer"]...), ", ") ||
		d.Teams != strings.Join(fields["group"], ", ") || d.Characters != strings.Join(fields["character"], ", ") {
		return nil
	}
	return tags
}

func (f file) description(root *os.Root) (description, error) {
	const limit = 8 << 20
	var d description
	var buf bytes.Buffer
	if f.entry != nil {
		if f.entry.UncompressedSize64 > limit {
			return d, fmt.Errorf("描述文件超过 8 MiB")
		}
		if err := cbz.CopyVerifiedEntry(&buf, f.entry); err != nil {
			return d, err
		}
	} else {
		in, err := root.Open(filepath.FromSlash(f.name))
		if err != nil {
			return d, err
		}
		defer in.Close()
		if _, err = io.Copy(&buf, io.LimitReader(in, limit+1)); err != nil {
			return d, err
		}
		if buf.Len() > limit {
			return d, fmt.Errorf("描述文件超过 8 MiB")
		}
	}
	data := bytes.TrimPrefix(buf.Bytes(), []byte("\ufeff"))
	err := cbz.DecodeMetadata(bytes.NewReader(data), &d)
	return d, err
}

// Only consider a nested description when all pages have the same top-level
// wrapper. A chapter's own ComicInfo must not become the whole book's title.
func (item *Item) metadata(root *os.Root, files []file, pages []file, r Rule) {
	var d description
	dirs := []string{"."}
	if item.Kind == "zip" {
		wrapper, _, ok := strings.Cut(pages[0].name, "/")
		if ok {
			for _, p := range pages {
				if !strings.HasPrefix(p.name, wrapper+"/") {
					ok = false
					break
				}
			}
			if ok {
				dirs = append(dirs, wrapper)
			}
		}
	}
	for _, dir := range dirs {
		var candidates []file
		for _, f := range files {
			if item.Kind != "zip" || path.Dir(f.name) == dir {
				candidates = append(candidates, f)
			}
		}
		if len(candidates) == 0 {
			continue
		}
		if len(candidates) > 1 {
			item.Warnings = append(item.Warnings, "同层发现多份 ComicInfo.xml，已跳过")
			continue
		}
		data, err := candidates[0].description(root)
		if err != nil {
			item.Warnings = append(item.Warnings, "ComicInfo.xml 读取失败："+err.Error())
			continue
		}
		d = data
		break
	}
	choose := func(label, value, fallback string) string {
		value = strings.TrimSpace(value)
		if value == "" {
			return fallback
		}
		if fallback != "" && value != fallback {
			item.Warnings = append(item.Warnings, fmt.Sprintf("%s采用 ComicInfo 的“%s”，目录规则为“%s”", label, value, fallback))
		}
		return value
	}
	m := &item.Metadata
	if title := strings.TrimSpace(d.Title); title != "" {
		m.Title = title
	}
	m.Language = choose("语言", d.LanguageISO, r.Language)
	m.Series = choose("系列", d.Series, r.Series)
	m.Folder = r.Folder
	m.Number = strings.TrimSpace(d.Number)
	m.Volume = strings.TrimSpace(d.Volume)
	m.URL = strings.TrimSpace(d.Web)
	m.Notes = strings.TrimSpace(d.Summary)
	if notes := strings.TrimSpace(d.Notes); notes != "" && notes != m.Notes {
		if m.Notes != "" {
			m.Notes += "\n"
		}
		m.Notes += notes
	}
	seen := map[Tag]bool{}
	add := func(ns, name string) {
		t := Tag{ns, strings.TrimSpace(name)}
		if t.Name == "" || seen[t] {
			return
		}
		seen[t] = true
		m.Tags = append(m.Tags, t)
	}
	list := func(text string) []string {
		return strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(",，;；、", r) })
	}
	tags := func(namespace, text string, extra ...string) {
		accepts := func(ns string) bool {
			return ns == namespace || slices.Contains(extra, ns)
		}
		for _, raw := range list(text) {
			raw = strings.TrimSpace(raw)
			ns, name, _ := cbz.ParseLocalTag(raw)
			ns = strings.ToLower(ns)
			if name != "" && ns != "" && (namespace == "tag" || accepts(ns)) {
				add(ns, name)
			} else if prefix, literal, ok := strings.Cut(raw, ":"); ok && literal != "" && accepts(strings.ToLower(prefix)) {
				// Writer can contain a literal such as artist:Jane (edition: limited).
				add(strings.ToLower(prefix), literal)
			} else {
				add(namespace, raw)
			}
		}
	}
	if packed := d.packagedTags(); packed != nil {
		for _, tag := range packed {
			add(tag.Namespace, tag.Name)
		}
	} else {
		tags("artist", d.Writer, "cosplayer")
		tags("artist", d.Penciller)
		tags("group", d.Teams)
		tags("character", d.Characters)
		tags("tag", d.Tags)
	}
	for _, genre := range list(d.Genre) {
		genre = strings.TrimSpace(genre)
		if m.Category == "" && cbz.Category(genre) != "" {
			m.Category = cbz.Category(genre)
		} else {
			add("tag", genre)
		}
	}
	fallbackTag := func(ns, label, rule string) {
		if rule == "" || seen[Tag{ns, rule}] {
			return
		}
		for _, tag := range m.Tags {
			if tag.Namespace == ns {
				choose(label, tag.Name, rule)
				return
			}
		}
		add(ns, rule)
	}
	fallbackTag("artist", "作者", r.Artist)
	fallbackTag("group", "社团", r.Group)
}
