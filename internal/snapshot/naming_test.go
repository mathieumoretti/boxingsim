package snapshot

import (
	"testing"
	"time"
)

func TestSanitizeName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", "snapshot"},
		{"Pre-Reset", "pre-reset"},
		{"  my world! v2  ", "my-world-v2"},
		{"___", "snapshot"},
		{"a--b", "a-b"},
		{"-lead", "lead"},
	}
	for _, c := range cases {
		if got := SanitizeName(c.in); got != c.want {
			t.Errorf("SanitizeName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestNewDirName(t *testing.T) {
	ts := time.Date(2026, 12, 20, 14, 30, 0, 0, time.UTC)
	if got := NewDirName("pre-reset", ts); got != "2026-12-20T14-30-00Z-pre-reset" {
		t.Errorf("NewDirName = %q", got)
	}
	// Local time input must be converted to UTC.
	local := time.Date(2026, 12, 20, 14, 30, 0, 0, time.FixedZone("UTC+2", 7200))
	if got := NewDirName("x", local); got != "2026-12-20T12-30-00Z-x" {
		t.Errorf("NewDirName(local) = %q, want UTC conversion", got)
	}
}
