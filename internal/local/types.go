// Package local reads image directories and ZIPs without changing the originals.
package local

// Rule paths are slash-separated relative to Source.Root, with "." for the root.
// Blank fields inherit their parent values. "-" clears inherited metadata.
type Rule struct {
	Path     string `json:"path"`
	Mode     string `json:"mode"`
	Artist   string `json:"artist"`
	Group    string `json:"group"`
	Language string `json:"language"`
	Folder   string `json:"folder"`
	Series   string `json:"series"`
	Children string `json:"children"`
	Merge    bool   `json:"merge"`
}

type Ignored struct {
	Path string `json:"path"`
	Hash string `json:"hash"`
}

type Source struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Root     string    `json:"root"`
	Disabled bool      `json:"disabled"`
	Rules    []Rule    `json:"rules"`
	Ignored  []Ignored `json:"ignored"`
}

type Tag struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

// Folder, Series, Number and Volume are hints only, never assignments.
type Metadata struct {
	Title    string `json:"title"`
	Language string `json:"language"`
	Category string `json:"category"`
	Notes    string `json:"notes"`
	URL      string `json:"url"`
	Series   string `json:"series"`
	Number   string `json:"number"`
	Volume   string `json:"volume"`
	Folder   string `json:"folder"`
	Tags     []Tag  `json:"tags"`
}

// Hash compares image contents in reading order. Payload also includes the
// projected CBZ filenames and is independent of the last registered archive.
type Item struct {
	Path     string   `json:"path"`
	Kind     string   `json:"kind"`
	Hash     string   `json:"hash"`
	Payload  string   `json:"payload"`
	Pages    int      `json:"pages"`
	Mixed    bool     `json:"mixed"`
	Metadata Metadata `json:"metadata"`
	Warnings []string `json:"warnings"`

	MergeAnchor string `json:"-"`
}

type Inventory struct {
	Items    []Item   `json:"items"`
	Gaps     []Gap    `json:"gaps"`
	Warnings []string `json:"warnings"`
}

// An unreadable ZIP is independent of its parent directory's images.
// A directory named *.zip can still contain chapters.
type Gap struct {
	Path   string `json:"path"`
	ZIP    bool   `json:"zip"`
	Reason string `json:"-"` // Empty for deliberate exclusions. Already part of Warnings.
}

// Record keeps the last accepted original and its metadata separate from
// user edits. A detached book retains its fingerprints but has no SourceID.
type Record struct {
	SourceID string   `json:"source_id"`
	Path     string   `json:"path"`
	Kind     string   `json:"kind"`
	Hash     string   `json:"hash"`
	Payload  string   `json:"payload"`
	Metadata Metadata `json:"metadata"`
	Excluded []Tag    `json:"excluded"`
	Manual   []string `json:"manual,omitempty"`

	MergeAnchor string `json:"merge_anchor,omitempty"`
}
