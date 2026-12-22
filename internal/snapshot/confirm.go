package snapshot

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// ConfirmInput carries everything DecideConfirm needs to decide whether a
// destructive load may proceed (MAT-45).
type ConfirmInput struct {
	Force       bool
	Interactive bool
	In          io.Reader
	Out         io.Writer
	Warnings    []string
}

// DecideConfirm implements the load-confirmation policy:
//   - Force: proceed unconditionally, never reading In and printing nothing.
//   - Non-interactive without Force: refuse with an error pointing at --force.
//   - Interactive: show each warning, prompt "Overwrite target database? [y/N]",
//     and only "y"/"yes" (case-insensitive) confirms. Any other answer or EOF
//     is a refusal reported as a distinct non-nil error — never a silent proceed.
func DecideConfirm(ci ConfirmInput) (bool, error) {
	if ci.Force {
		return true, nil
	}
	if !ci.Interactive {
		return false, errors.New("refused: loading overwrites the target database — re-run with --force to proceed without prompting")
	}

	for _, w := range ci.Warnings {
		fmt.Fprintln(ci.Out, w)
	}
	fmt.Fprint(ci.Out, "Overwrite target database? [y/N] ")

	answer, err := bufio.NewReader(ci.In).ReadString('\n')
	if err != nil && answer == "" {
		return false, errors.New("refused: no answer to confirmation prompt (EOF) — re-run with --force to proceed")
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return true, nil
	default:
		return false, errors.New("refused: confirmation answer was not \"y\"/\"yes\"")
	}
}
