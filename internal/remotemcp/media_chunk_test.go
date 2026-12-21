package remotemcp

import (
	"bytes"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestStageMediaChunk(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var server Server
	const stage = ".upload-fixture"
	conflict := func(offset int64, part string) {
		t.Helper()
		if _, _, err := server.stageMediaChunk(root, stage, offset, 8, []byte(part)); !errors.Is(err, storage.ErrConflict) {
			t.Fatalf("expected offset conflict at %d, got %v", offset, err)
		}
	}
	conflict(4, "efgh")
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			next, ready, err := server.stageMediaChunk(root, stage, 0, 8, []byte("abcd"))
			if err != nil || next != 4 || ready != "" {
				t.Errorf("retry changed upload progress, got %d, %q, %v", next, ready, err)
			}
		})
	}
	group.Wait()
	conflict(0, "abXd")
	conflict(3, "defg")
	conflict(5, "fgh")
	next, ready, err := server.stageMediaChunk(root, stage, 4, 8, []byte("efgh"))
	if err != nil || next != 8 || ready == "" {
		t.Fatalf("could not finish upload: %v", err)
	}
	conflict(4, "efgh")
	if data, err := root.ReadFile(ready); err != nil || !bytes.Equal(data, []byte("abcdefgh")) {
		t.Fatalf("staged bytes changed: %v", err)
	}
}
