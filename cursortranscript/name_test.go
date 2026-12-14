package cursortranscript

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestNameAndRevisionReadOnlyTheComposerRecord(t *testing.T) {
	store := fixtureStore(t)
	for _, id := range []string{"root", "child", "headerless"} {
		tree, err := store.Tree(id)
		if err != nil {
			t.Fatal(err)
		}
		name, err := store.Name(id)
		if err != nil || name != tree.Composer.Data.Name || name == "" {
			t.Fatalf("Name(%s) = %q, %v; the tree says %q", id, name, err, tree.Composer.Data.Name)
		}
	}
	a, err := store.Revision("root")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := store.Revision("root")
	b, _ := store.Revision("child")
	if a == "" || a != again || a == b {
		t.Fatalf("revisions %q %q %q", a, again, b)
	}
	ra, err := store.RecordRevision("root")
	if err != nil || ra == "" || ra == a {
		t.Fatalf("record revision %q, %v", ra, err)
	}
	// "null" holds a composerData row whose value is NULL.
	for _, id := range []string{"data-less", "nope", "null"} {
		if _, err := store.Name(id); !errors.Is(err, ErrNoComposer) {
			t.Fatalf("Name(%s) = %v, want ErrNoComposer", id, err)
		}
		if _, err := store.RecordRevision(id); !errors.Is(err, ErrNoComposer) {
			t.Fatalf("RecordRevision(%s) = %v, want ErrNoComposer", id, err)
		}
		if _, err := store.Revision(id); !errors.Is(err, ErrNoComposer) {
			t.Fatalf("Revision(%s) = %v, want ErrNoComposer", id, err)
		}
		if _, err := store.Tree(id); !errors.Is(err, ErrNoComposer) {
			t.Fatalf("Tree(%s) = %v, want ErrNoComposer", id, err)
		}
	}
}

func TestUndecodableComposerIsNotErrNoComposer(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("testdata", "store.vscdb"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "state.vscdb")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO cursorDiskKV VALUES (?, ?)`, "composerData:garbled", "{not json"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.Name("garbled"); err == nil || errors.Is(err, ErrNoComposer) {
		t.Fatalf("Name(garbled) = %v, want a decode error that is not ErrNoComposer", err)
	}
}
