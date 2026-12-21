package settings

import "testing"

func TestPreparePortableLeavesInputCollectionsUnchanged(t *testing.T) {
	s := Settings{CodexAutoReset: []string{"UPPER@EXAMPLE.INVALID"}, CodexNoCredits: []string{"OTHER@EXAMPLE.INVALID"}}
	prepared, err := PreparePortable(s)
	if err != nil {
		t.Fatal(err)
	}
	if s.CodexAutoReset[0] != "UPPER@EXAMPLE.INVALID" || s.CodexNoCredits[0] != "OTHER@EXAMPLE.INVALID" {
		t.Fatal("portable preparation changed the source snapshot")
	}
	if prepared.CodexAutoReset[0] != "upper@example.invalid" || prepared.CodexNoCredits[0] != "other@example.invalid" {
		t.Fatal("portable preparation did not normalize its detached copy")
	}
}
