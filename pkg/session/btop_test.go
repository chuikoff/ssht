package session

import (
	"slices"
	"testing"
)

func TestBtopSSHArgs(t *testing.T) {
	got := BtopSSHArgs("edge-west")
	want := []string{"-o", "IdentitiesOnly=yes", "-t", "--", "edge-west", "btop"}
	if !slices.Equal(got, want) {
		t.Fatalf("BtopSSHArgs = %q, want %q", got, want)
	}
}
