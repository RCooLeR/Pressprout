package downloads

import (
	"errors"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestBundleFilenames(t *testing.T) {
	for _, name := range []string{"News #1.pdf", "A & B.txt", "Прескіт.zip", "猫.png", "console.txt", "com10.csv"} {
		if !bundleFilename(name) {
			t.Errorf("rejected portable member %q", name)
		}
	}
	for _, name := range []string{".", "..", "files/note", `files\note`, "NUL", "con .txt", "CONOUT$.t", "lpt¹.csv",
		"com1.txt", "x:y", "file.", "end ", "bad\nfile", "nul\x00name", "x\xff", strings.Repeat("a", 256)} {
		if bundleFilename(name) {
			t.Errorf("accepted nonportable member %q", name)
		}
	}
}

func TestBundleMemberSelection(t *testing.T) {
	for _, tc := range []struct {
		secondName string
		secondSize int64
		invalid    bool
	}{
		{"Notes.pdf", 1, false},
		{"Résumé.PDF", 1, true},
		{"re\u0301sume\u0301.pdf", 1, true},
		{"Notes.pdf", MaxFileBytes, true},
		{"Notes.pdf", 0, true},
	} {
		files := []storage.PrivateFileVersion{{Name: "Résumé.pdf", Size: 9}, {Name: tc.secondName, Size: tc.secondSize}}
		if err := validateBundleFiles(files); (err == nil) == tc.invalid || err != nil && !errors.Is(err, storage.ErrInvalid) {
			t.Fatalf("second member %q/%d: %v", tc.secondName, tc.secondSize, err)
		}
	}
}
