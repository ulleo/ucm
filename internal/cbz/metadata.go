package cbz

import (
	"encoding/csv"
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

// Consume to EOF to reject multiple XML roots.
func DecodeMetadata(r io.Reader, doc any) error {
	decoder := xml.NewDecoder(r)
	readRoot := false
	for {
		token, err := decoder.Token()
		if err == io.EOF && readRoot {
			return nil
		}
		if err != nil {
			return err
		}
		switch t := token.(type) {
		case xml.StartElement:
			if readRoot {
				return errors.New("ComicInfo 存在多个根节点")
			}
			if err := decoder.DecodeElement(doc, &t); err != nil {
				return err
			}
			readRoot = true
		case xml.CharData:
			if strings.TrimSpace(string(t)) != "" {
				return errors.New("ComicInfo 包含无效文本")
			}
		}
	}
}

// FormatTag puts the identity in the final parenthesized suffix. The display
// may contain a colon, and the original name can itself contain parentheses.
func ParseTag(raw string) (ns, name, display string) {
	value := raw
	if strings.HasSuffix(raw, ")") {
		depth := 1
		for i := len(raw) - 2; i > 0 && depth > 0; i-- {
			switch raw[i] {
			case ')':
				depth++
			case '(':
				depth--
				if depth == 0 && strings.Contains(raw[i+1:], ":") {
					display, value = raw[:i], raw[i+1:len(raw)-1]
				}
			}
		}
	}
	ns, name, _ = strings.Cut(value, ":")
	return ns, name, display
}

// In Tags, "tag:Alice(female:snow)" can mean either a literal name or a
// translation containing a colon. Write ambiguous local tags as
// :display:namespace:name, escaping separators before the literal name.
var escapeTag = strings.NewReplacer("%", "%25", ":", "%3A")
var unescapeTag = strings.NewReplacer("%25", "%", "%3A", ":")

func (t tag) format(local bool) string {
	value := t.namespace + ":" + t.name
	display := strings.Join(strings.Fields(icons.ReplaceAllString(t.display, "")), " ")
	if display == t.name {
		display = ""
	}
	if display != "" {
		value = display + "(" + value + ")"
	}
	if local {
		ns, name, _ := ParseTag(value)
		_, suffix, _ := strings.Cut(t.name, "(")
		if ns != t.namespace || name != t.name || strings.ContainsAny(t.namespace, "()") ||
			strings.Contains(display, ":") || strings.Contains(suffix, ":") {
			return ":" + escapeTag.Replace(display) + ":" + escapeTag.Replace(t.namespace) + ":" + t.name
		}
	}
	return value
}

func ParseLocalTag(raw string) (ns, name, display string) {
	fields, escaped := strings.CutPrefix(raw, ":")
	if !escaped {
		return ParseTag(raw)
	}
	display, fields, _ = strings.Cut(fields, ":")
	ns, name, _ = strings.Cut(fields, ":")
	return unescapeTag.Replace(ns), name, unescapeTag.Replace(display)
}

// SplitLocalTags reads the single CSV record emitted in a local CBZ's Tags.
func SplitLocalTags(text string) ([]string, error) {
	reader := csv.NewReader(strings.NewReader(text))
	reader.TrimLeadingSpace = true
	rows, err := reader.ReadAll()
	if err != nil || len(rows) != 1 {
		return nil, errors.New("本地 CBZ 的标签列表格式不正确")
	}
	return rows[0], nil
}
