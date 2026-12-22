package walker

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestWalkFiltersExtAndExclusions(t *testing.T) {
	dir := t.TempDir()
	for _, rel := range []string{"a.md", "b.exe", "node_modules/c.md", "sub/d.txt"} {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	out := make(chan string, 16)
	opt := Options{
		Exts:    map[string]bool{".md": true, ".txt": true},
		Exclude: []string{"node_modules"},
	}
	if err := Walk(context.Background(), dir, opt, out); err != nil {
		t.Fatal(err)
	}
	close(out)

	var got []string
	for p := range out {
		rel, _ := filepath.Rel(dir, p)
		got = append(got, rel)
	}
	sort.Strings(got)

	want := []string{"a.md", filepath.Join("sub", "d.txt")}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}
