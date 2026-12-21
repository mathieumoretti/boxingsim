package snapshot

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// dumpFileName is the fixed dump file name inside a snapshot directory.
const dumpFileName = "snapshot.dump"

// SHA256File returns the lowercase hex SHA-256 digest of the file at path.
func SHA256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hash %s: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Verify checks that dir contains a snapshot.dump matching m's recorded
// size and SHA-256 digest. It rejects a missing dump, a zero-byte dump,
// a size mismatch, and a digest mismatch. This must run before any
// restore happens (MAT-45).
func Verify(dir string, m *Manifest) error {
	path := filepath.Join(dir, dumpFileName)
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("snapshot dump missing: %w", err)
	}
	if info.Size() == 0 {
		return fmt.Errorf("snapshot dump is zero bytes")
	}
	if info.Size() != m.DumpBytes {
		return fmt.Errorf("snapshot dump size mismatch: file %d bytes, manifest %d bytes", info.Size(), m.DumpBytes)
	}
	sha, err := SHA256File(path)
	if err != nil {
		return err
	}
	if sha != m.DumpSHA256 {
		return fmt.Errorf("snapshot dump checksum mismatch: file %s, manifest %s", sha, m.DumpSHA256)
	}
	return nil
}
