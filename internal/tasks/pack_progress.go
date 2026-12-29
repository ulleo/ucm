package tasks

// PackProgress separates work in temporary archives from committed results.
// Fraction estimates progress across books. Only a terminal task is complete.
type PackProgress struct {
	All           bool    `json:"all"`
	Stage         string  `json:"stage"`
	GroupSize     int     `json:"group_size"`
	GroupDone     int     `json:"group_done"`
	NextGroupSize int     `json:"next_group_size,omitempty"`
	NextGroupDone int     `json:"next_group_done,omitempty"`
	Success       int     `json:"success"`
	Skipped       int     `json:"skipped"`
	Failed        int     `json:"failed"`
	Bytes         int64   `json:"bytes"`
	ElapsedMS     int64   `json:"elapsed_ms"`
	ReportedAtMS  int64   `json:"reported_at_ms"`
	Rate          float64 `json:"rate"`
	Fraction      float64 `json:"fraction"`
}
