package snapshot

import (
	"strings"
	"time"
)

// defaultName is the snapshot name used when none is given.
const defaultName = "snapshot"

// dirTimestampFormat is the directory-name timestamp format. Colons are
// kept out of the directory name, which matters on Windows.
const dirTimestampFormat = "2006-01-02T15-04-05Z"

// dirNamePrefixLen is the length of the directory-name timestamp prefix
// (timestamp plus the separating dash).
const dirNamePrefixLen = len(dirTimestampFormat) + 1

// SanitizeName normalizes a user-supplied snapshot name to a safe
// directory-name fragment: empty or blank-only input becomes "snapshot",
// letters are lowercased, every character outside [a-z0-9-] becomes a
// single dash, and leading/trailing dashes are trimmed.
func SanitizeName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r >= 'A' && r <= 'Z' {
			r = r + ('a' - 'A')
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			continue
		}
		// Any other character becomes a separator; collapse consecutive ones.
		if b.Len() > 0 && b.String()[b.Len()-1] != '-' {
			b.WriteByte('-')
		}
	}
	s := strings.TrimRight(b.String(), "-")
	if s == "" {
		return defaultName
	}
	return s
}

// NewDirName builds the snapshot directory name
// <UTC-timestamp>-<sanitized-name> (timestamp prefix keeps listings
// chronological, MAT-45).
func NewDirName(name string, t time.Time) string {
	return t.UTC().Format(dirTimestampFormat) + "-" + SanitizeName(name)
}

// namePart returns the name fragment of a snapshot directory name
// (the part after the timestamp prefix), or the whole name if it is
// shorter than the prefix.
func namePart(dirName string) string {
	if len(dirName) > dirNamePrefixLen {
		return dirName[dirNamePrefixLen:]
	}
	return dirName
}
