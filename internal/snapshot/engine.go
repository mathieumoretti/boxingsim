package snapshot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Engine abstracts the Postgres tooling used to dump/restore the
// database (docker container or native PATH binaries, MAT-45).
type Engine interface {
	Kind() string                                // "docker" or "native"
	Version(ctx context.Context) (string, error) // e.g. "PostgreSQL 16.13"
	Dump(ctx context.Context, dbName string, out io.Writer) error
	Restore(ctx context.Context, dbName string, in io.Reader) error
}

// EngineConfig carries everything engine selection and execution need.
type EngineConfig struct {
	DBName          string
	Host            string
	Port            int
	User            string
	Password        string
	DockerContainer string
	Prober          func(ctx context.Context, container, user, dbName string) error // nil → default docker probe
	Lookup          func(name string) (string, error)                               // nil → exec.LookPath
}

// ParseMajor extracts the first digit run of a version string,
// e.g. "PostgreSQL 16.13" → 16. Unparseable input → 0.
func ParseMajor(version string) int {
	i := 0
	for i < len(version) && (version[i] < '0' || version[i] > '9') {
		i++
	}
	j := i
	for j < len(version) && version[j] >= '0' && version[j] <= '9' {
		j++
	}
	if i == j {
		return 0
	}
	n, err := strconv.Atoi(version[i:j])
	if err != nil {
		return 0
	}
	return n
}

// serverVersionToken returns the first whitespace-delimited token of a
// `SELECT version()` string that carries a numeric major version
// (e.g. "PostgreSQL 16.14 (Debian ...)" → "16.14"), or "" if none does.
func serverVersionToken(version string) string {
	for _, tok := range strings.Fields(version) {
		if ParseMajor(tok) > 0 {
			return tok
		}
	}
	return ""
}

// SelectEngine picks the usable engine (MAT-45):
//   - Docker, if a container is configured and the probe (injected Prober,
//     else the default docker psql probe) succeeds — the probe is
//     instance-keyed (container + user + DB), so a container that exists
//     but does not hold the configured database is never selected.
//   - Native, if pg_dump is on PATH.
//   - Otherwise an error carrying both failure reasons.
func SelectEngine(ctx context.Context, cfg EngineConfig) (Engine, error) {
	var dockerReason, nativeReason string

	if cfg.DockerContainer != "" {
		prober := cfg.Prober
		if prober == nil {
			prober = defaultDockerProbe
		}
		if err := prober(ctx, cfg.DockerContainer, cfg.User, cfg.DBName); err != nil {
			dockerReason = fmt.Sprintf("docker probe failed: %v", err)
		} else {
			return dockerEngine{cfg: cfg}, nil
		}
	} else {
		dockerReason = "no docker container configured"
	}

	lookup := cfg.Lookup
	if lookup == nil {
		lookup = exec.LookPath
	}
	if _, err := lookup("pg_dump"); err == nil {
		return nativeEngine{cfg: cfg}, nil
	}
	nativeReason = "pg_dump not found in PATH"

	return nil, errors.New("no usable Postgres tooling — " + dockerReason + "; " + nativeReason)
}

// defaultDockerProbe checks the container holds a reachable database for
// the configured user: `docker exec <c> psql -U <user> -d <db> -c SELECT 1`.
func defaultDockerProbe(ctx context.Context, container, user, dbName string) error {
	cmd := exec.CommandContext(ctx, "docker", "exec", container,
		"psql", "-U", user, "-d", dbName, "-c", "SELECT 1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// dockerEngine runs pg_dump/pg_restore inside the container.
type dockerEngine struct {
	cfg EngineConfig
}

func (e dockerEngine) Kind() string { return "docker" }

func (e dockerEngine) Version(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", "exec", e.cfg.DockerContainer, "pg_dump", "--version")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (e dockerEngine) Dump(ctx context.Context, dbName string, out io.Writer) error {
	cmd := exec.CommandContext(ctx, "docker", "exec", e.cfg.DockerContainer,
		"pg_dump", "-U", e.cfg.User, "-d", dbName, "-Fc", "--no-owner", "--no-privileges")
	cmd.Stdout = out
	return runCaptured(cmd)
}

func (e dockerEngine) Restore(ctx context.Context, dbName string, in io.Reader) error {
	cmd := exec.CommandContext(ctx, "docker", "exec", "-i", e.cfg.DockerContainer,
		"pg_restore", "-U", e.cfg.User, "-d", dbName,
		"--clean", "--if-exists", "--no-owner", "--no-privileges", "--single-transaction")
	cmd.Stdin = in
	return runCaptured(cmd)
}

// nativeEngine uses pg_dump/pg_restore from PATH, with the password
// passed via PGPASSWORD in the environment — never on argv.
type nativeEngine struct {
	cfg EngineConfig
}

func (e nativeEngine) Kind() string { return "native" }

// envWithPassword returns the process environment plus PGPASSWORD.
func (e nativeEngine) envWithPassword() []string {
	return append(os.Environ(), "PGPASSWORD="+e.cfg.Password)
}

func (e nativeEngine) Version(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, "pg_dump", "--version")
	cmd.Env = e.envWithPassword()
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (e nativeEngine) Dump(ctx context.Context, dbName string, out io.Writer) error {
	cmd := exec.CommandContext(ctx, "pg_dump",
		"-h", e.cfg.Host, "-p", strconv.Itoa(e.cfg.Port), "-U", e.cfg.User, "-d", dbName,
		"-Fc", "--no-owner", "--no-privileges")
	cmd.Env = e.envWithPassword()
	cmd.Stdout = out
	return runCaptured(cmd)
}

func (e nativeEngine) Restore(ctx context.Context, dbName string, in io.Reader) error {
	cmd := exec.CommandContext(ctx, "pg_restore",
		"-h", e.cfg.Host, "-p", strconv.Itoa(e.cfg.Port), "-U", e.cfg.User, "-d", dbName,
		"--clean", "--if-exists", "--no-owner", "--no-privileges", "--single-transaction")
	cmd.Env = e.envWithPassword()
	cmd.Stdin = in
	return runCaptured(cmd)
}

// runCaptured runs cmd and, on failure, returns an error carrying the
// tool's stderr — a bare "exit status 1" from pg_dump/pg_restore discards
// the one fact that explains why the dump or restore failed. The captured
// output is bounded so a chatty tool cannot bloat the error.
func runCaptured(cmd *exec.Cmd) error {
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if msg := strings.TrimSpace(errBuf.String()); msg != "" {
		if len(msg) > 4096 {
			msg = "…" + msg[len(msg)-4096:]
		}
		return fmt.Errorf("%w: %s", err, msg)
	}
	return err
}
