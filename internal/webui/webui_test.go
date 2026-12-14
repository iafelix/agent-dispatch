package webui

import (
	"io/fs"
	"testing"
)

func TestFSIsReadable(t *testing.T) {
	// The folder always holds at least the placeholder, and the built UI after `npm run build`.
	entries, err := fs.ReadDir(FS(), ".")
	if err != nil || len(entries) == 0 {
		t.Fatalf("entries = %v, err = %v", entries, err)
	}
}
