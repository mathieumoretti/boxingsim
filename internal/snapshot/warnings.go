package snapshot

import "fmt"

// LiveState describes the target database about to be overwritten by a
// load (MAT-45).
type LiveState struct {
	DBName         string
	GooseVersion   int64
	ActiveBackends int
}

// BuildGateErrors returns the hard-stop conditions for loading snapshot m
// over live. A goose (migration) mismatch is a gate: loading across an
// unapplied or rolled-back migration can corrupt rows. A db_name mismatch
// is deliberately NOT a gate — cross-DB loads are the test-fixture case
// (design decision, MAT-45).
func BuildGateErrors(m *Manifest, live LiveState) []string {
	var gates []string
	if m.GooseVersion != live.GooseVersion {
		gates = append(gates, fmt.Sprintf(
			"schema drift: snapshot goose version %d, live database goose version %d — run --force only if the difference is understood",
			m.GooseVersion, live.GooseVersion))
	}
	return gates
}

// BuildWarnings returns the advisory warnings for loading snapshot m over
// live, in stable order: db_name mismatch first, then active backends.
func BuildWarnings(m *Manifest, live LiveState) []string {
	var warns []string
	if m.DBName != live.DBName {
		warns = append(warns, fmt.Sprintf(
			"snapshot was taken from database %q, target is %q", m.DBName, live.DBName))
	}
	if live.ActiveBackends > 0 {
		warns = append(warns, fmt.Sprintf(
			"%d active connections on target (stop dev server/worker first)", live.ActiveBackends))
	}
	return warns
}
