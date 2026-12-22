package snapshot

import (
	"strings"
	"testing"
)

func TestGateErrorsGooseMismatchOnly(t *testing.T) {
	m := &Manifest{DBName: "boxing", GooseVersion: 14}
	// Same goose, different db → warning case, NOT a gate.
	gates := BuildGateErrors(m, LiveState{DBName: "test_snap", GooseVersion: 14, ActiveBackends: 0})
	if len(gates) != 0 {
		t.Errorf("db_name mismatch must not be a gate: %v", gates)
	}
	// Goose drift → gate.
	gates = BuildGateErrors(m, LiveState{DBName: "boxing", GooseVersion: 15, ActiveBackends: 0})
	if len(gates) != 1 {
		t.Errorf("goose mismatch must be a gate, got %v", gates)
	}
}

func TestWarningsContent(t *testing.T) {
	m := &Manifest{DBName: "boxing", GooseVersion: 14}
	warns := BuildWarnings(m, LiveState{DBName: "test_snap", GooseVersion: 14, ActiveBackends: 2})
	joined := strings.Join(warns, " | ")
	if !strings.Contains(joined, "boxing") || !strings.Contains(joined, "test_snap") {
		t.Errorf("db mismatch warning missing: %q", joined)
	}
	if !strings.Contains(joined, "2 active connections") {
		t.Errorf("active backends warning missing: %q", joined)
	}
	// No problems → no warnings.
	warns = BuildWarnings(m, LiveState{DBName: "boxing", GooseVersion: 14, ActiveBackends: 0})
	if len(warns) != 0 {
		t.Errorf("expected no warnings, got %v", warns)
	}
}
