package snapshot

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Resolver resolves snapshot names to snapshot directories inside a
// base directory (MAT-45).
type Resolver struct {
	BaseDir string
}

// NewResolver returns a Resolver over baseDir.
func NewResolver(baseDir string) *Resolver {
	return &Resolver{BaseDir: baseDir}
}

// entry pairs a snapshot directory path with its manifest.
type entry struct {
	dir string
	m   *Manifest
}

// loadEntries scans BaseDir for snapshot directories. Directories without
// a readable, schema-valid manifest are reported as orphan names (never an
// error). A missing base directory yields empty results.
// Entries are sorted by CreatedAt descending, then directory name
// descending, so the first entry of a shared name is the newest.
func (r *Resolver) loadEntries() ([]entry, []string, error) {
	des, err := os.ReadDir(r.BaseDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("read snapshot dir %s: %w", r.BaseDir, err)
	}

	var entries []entry
	var orphans []string
	for _, d := range des {
		if !d.IsDir() {
			continue
		}
		dir := filepath.Join(r.BaseDir, d.Name())
		m, err := ReadManifest(dir)
		if err != nil {
			orphans = append(orphans, d.Name())
			continue
		}
		entries = append(entries, entry{dir: dir, m: m})
	}

	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].m.CreatedAt.Equal(entries[j].m.CreatedAt) {
			return entries[i].m.CreatedAt.After(entries[j].m.CreatedAt)
		}
		return filepath.Base(entries[i].dir) > filepath.Base(entries[j].dir)
	})
	sort.Strings(orphans)

	return entries, orphans, nil
}

// List returns the manifests under BaseDir sorted newest-first, plus the
// names of orphan directories (no valid manifest), which are noted but
// never an error. A missing base directory yields (nil, nil, nil).
func (r *Resolver) List() ([]*Manifest, []string, error) {
	entries, orphans, err := r.loadEntries()
	if err != nil {
		return nil, nil, err
	}
	if entries == nil {
		// Base dir absent: List is (nil, nil, nil).
		return nil, orphans, nil
	}
	ms := make([]*Manifest, 0, len(entries))
	for _, e := range entries {
		ms = append(ms, e.m)
	}
	return ms, orphans, nil
}

// Resolve finds the snapshot directory for name: an exact manifest-name
// match wins (newest first), otherwise a unique snapshot-dir-name prefix
// match is used. Unknown and ambiguous names are hard errors that list
// the available candidates.
func (r *Resolver) Resolve(name string) (string, error) {
	entries, _, err := r.loadEntries()
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		return "", fmt.Errorf("no snapshots found in %s", r.BaseDir)
	}

	// 1. Exact manifest-name match (entries are newest-first).
	for _, e := range entries {
		if e.m.Name == name {
			return e.dir, nil
		}
	}

	// 2. Unique dir-name prefix match on the name fragment.
	var matches []entry
	for _, e := range entries {
		if strings.HasPrefix(namePart(filepath.Base(e.dir)), name) {
			matches = append(matches, e)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0].dir, nil
	case 0:
		return "", fmt.Errorf("unknown snapshot %q (available: %s)", name, candidateList(entries))
	default:
		return "", fmt.Errorf("ambiguous snapshot %q (matches: %s)", name, candidateList(matches))
	}
}

// candidateList formats entries as a comma-separated "name (dir)" list.
func candidateList(entries []entry) string {
	parts := make([]string, 0, len(entries))
	for _, e := range entries {
		parts = append(parts, fmt.Sprintf("%q (%s)", e.m.Name, filepath.Base(e.dir)))
	}
	return strings.Join(parts, ", ")
}
