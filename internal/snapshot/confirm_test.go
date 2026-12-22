package snapshot

import (
	"bytes"
	"strings"
	"testing"
)

func TestConfirmForceSkipsPrompt(t *testing.T) {
	var buf bytes.Buffer
	// In is an empty reader — Force must not read from it or error on it.
	in := strings.NewReader("")
	ok, err := DecideConfirm(ConfirmInput{Force: true, In: in, Out: &buf})
	if !ok || err != nil {
		t.Fatalf("DecideConfirm(Force) = (%v, %v), want (true, nil)", ok, err)
	}
	if buf.Len() != 0 {
		t.Errorf("Force must not print a prompt, got %q", buf.String())
	}
}

func TestConfirmNonInteractiveRefuses(t *testing.T) {
	var buf bytes.Buffer
	ok, err := DecideConfirm(ConfirmInput{Force: false, Interactive: false, In: strings.NewReader("y\n"), Out: &buf})
	if ok || err == nil {
		t.Fatalf("non-interactive without Force must refuse, got (%v, %v)", ok, err)
	}
	if !strings.Contains(err.Error(), "--force") {
		t.Errorf("refusal message must point at --force, got %q", err.Error())
	}
}

func TestConfirmInteractiveYes(t *testing.T) {
	var buf bytes.Buffer
	ok, err := DecideConfirm(ConfirmInput{Force: false, Interactive: true, In: strings.NewReader("y\n"), Out: &buf})
	if !ok || err != nil {
		t.Fatalf("interactive y = (%v, %v), want (true, nil)", ok, err)
	}
	if !strings.Contains(buf.String(), "Overwrite target database? [y/N]") {
		t.Errorf("prompt not shown: %q", buf.String())
	}
}

func TestConfirmInteractiveNoRefuses(t *testing.T) {
	var buf bytes.Buffer
	ok, err := DecideConfirm(ConfirmInput{Force: false, Interactive: true, In: strings.NewReader("n\n"), Out: &buf})
	if ok {
		t.Fatal("interactive n must not confirm")
	}
	if err == nil {
		t.Error("refusal should be a non-nil error (reportable), got nil")
	}
}

func TestConfirmInteractiveEOFRefuses(t *testing.T) {
	var buf bytes.Buffer
	ok, err := DecideConfirm(ConfirmInput{Force: false, Interactive: true, In: strings.NewReader(""), Out: &buf})
	if ok || err == nil {
		t.Fatalf("EOF without input must refuse, got (%v, %v)", ok, err)
	}
}

func TestConfirmShowsWarnings(t *testing.T) {
	var buf bytes.Buffer
	ok, err := DecideConfirm(ConfirmInput{
		Force: false, Interactive: true,
		In: strings.NewReader("y\n"), Out: &buf,
		Warnings: []string{"2 active connections on target (stop dev server/worker first)"},
	})
	if !ok || err != nil {
		t.Fatalf("confirm = (%v, %v)", ok, err)
	}
	if !strings.Contains(buf.String(), "2 active connections") {
		t.Errorf("warning not shown in confirm block: %q", buf.String())
	}
}
