package cbz

import (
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
