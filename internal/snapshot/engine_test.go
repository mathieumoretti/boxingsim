package snapshot

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestParseMajor(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{{`PostgreSQL 16.13`, 16}, {"16.3", 16}, {"PostgreSQL 11.3 (Debian)", 11}, {"garbage", 0}}
	for _, c := range cases {
		if got := ParseMajor(c.in); got != c.want {
			t.Errorf("ParseMajor(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestSelectEnginePrefersDockerWhenProbeSucceeds(t *testing.T) {
	cfg := EngineConfig{
		DBName: "boxing", User: "boxing", DockerContainer: "boxing-postgres",
		Prober: func(context.Context, string, string, string) error { return nil },
	}
	eng, err := SelectEngine(context.Background(), cfg)
	if err != nil {
		t.Fatalf("SelectEngine: %v", err)
	}
	if eng.Kind() != "docker" {
		t.Fatalf("Kind = %q, want docker", eng.Kind())
	}
}

func TestSelectEngineWrongInstanceFallsBack(t *testing.T) {
	// The container exists but the configured DB does NOT live in it → probe fails →
	// the docker engine must not be selected (no silent cross-instance restore).
	cfg := EngineConfig{
		DBName: "test_snap", User: "boxing", DockerContainer: "boxing-postgres",
		Prober: func(context.Context, string, string, string) error {
			return errors.New(`psql: error: connection to database "test_snap" failed`)
		},
	}
	eng, err := SelectEngine(context.Background(), cfg)
	if err != nil {
		// Acceptable only if native tooling is absent on this machine.
		t.Logf("native fallback unavailable on this machine: %v", err)
		return
	}
	if eng.Kind() == "docker" {
		t.Fatal("probe failed but docker engine was selected — wrong-instance guard broken")
	}
}

func TestSelectEngineNoContainerNoNativeErrors(t *testing.T) {
	// Inject a failing lookup so the error branch is exercised deterministically,
	// even on machines where a native pg_dump happens to be on PATH.
	cfg := EngineConfig{
		DBName: "boxing", User: "boxing", DockerContainer: "",
		Lookup: func(string) (string, error) { return "", errors.New("not found") },
	}
	eng, err := SelectEngine(context.Background(), cfg)
	if err == nil {
		t.Fatalf("expected error when neither docker probe nor native pg_dump is available, got %v", eng)
	}
	if !strings.Contains(err.Error(), "docker") || !strings.Contains(err.Error(), "pg_dump") {
		t.Errorf("error must name both failure reasons, got %q", err.Error())
	}
}
