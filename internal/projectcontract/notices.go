package projectcontract

import "strings"

// NoticeMarkers returns the markers around the notice contribution of one
// Pack surface in the project notices.
func NoticeMarkers(packID, surface string) (start, end string) {
	prefix := "<!-- packy:project:" + packID + ":" + surface + ":notices:"
	return prefix + "start -->", prefix + "end -->"
}

// MergeNotice replaces the contribution between start and end with block, or
// appends block when the notices have no such contribution.
func MergeNotice(notices, block, start, end string) string {
	if fragment, found := ExtractNotice(notices, start, end); found {
		return strings.Replace(notices, fragment, block, 1)
	}
	trimmed := strings.TrimRight(notices, "\n")
	if trimmed == "" {
		return block + "\n"
	}
	return trimmed + "\n\n" + block + "\n"
}

// ExtractNotice returns the first contribution between start and end,
// markers included.
func ExtractNotice(notices, start, end string) (string, bool) {
	startIndex := strings.Index(notices, start)
	if startIndex < 0 {
		return "", false
	}
	relativeEnd := strings.Index(notices[startIndex+len(start):], end)
	if relativeEnd < 0 {
		return "", false
	}
	endIndex := startIndex + len(start) + relativeEnd + len(end)
	return notices[startIndex:endIndex], true
}
