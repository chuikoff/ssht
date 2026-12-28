package session

import (
	"slices"
	"testing"
)

func TestBtopSSHArgs(t *testing.T) {
	got := BtopSSHArgs("edge-west")
	want := []string{"-o", "IdentitiesOnly=yes", "-t", "--", "edge-west", "env", "LC_ALL=C.UTF-8", "LANG=C.UTF-8", "btop"}
	if !slices.Equal(got, want) {
		t.Fatalf("BtopSSHArgs = %q, want %q", got, want)
	}
}
