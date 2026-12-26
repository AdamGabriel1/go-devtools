package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	st, err := Open(context.Background(), filepath.Join(t.TempDir(), "idx.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func doc(path, content string) Doc {
	return Doc{Path: path, Ext: ".md", Size: int64(len(content)), MtimeNS: 1, Hash: 1, Content: content}
}

func TestBuildMatchEscapesTerms(t *testing.T) {
	if got, want := BuildMatch(`foo "bar" -x`), `"foo" """bar""" "-x"`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if BuildMatch("   ") != "" {
		t.Fatal("consulta vazia deveria virar string vazia")
	}
}

func TestSearchSurvivesFTSSyntax(t *testing.T) {
	st := openTemp(t)
	if _, err := st.Search(context.Background(), `c++ "x" AND (y`, SearchOptions{}); err != nil {
		t.Fatalf("sintaxe FTS vazou para o usuário: %v", err)
	}
}

func TestSearchRanksByRelevanceAndHighlights(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	if err := st.Apply(ctx, Batch{Upserts: []Doc{
		doc("/x/a.md", "gopher gopher gopher em todo lugar"),
		doc("/x/b.md", "um gopher só aqui e muito texto sobre outras coisas além disso"),
	}}); err != nil {
		t.Fatal(err)
	}

	hits, err := st.Search(ctx, "gopher", SearchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].Path != "/x/a.md" {
		t.Fatalf("ranking errado: %+v", hits)
	}
	if !strings.Contains(hits[0].Snippet, "[[gopher]]") {
		t.Fatalf("snippet sem destaque: %q", hits[0].Snippet)
	}
}

func TestDeleteRemovesFromFTS(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	st.Apply(ctx, Batch{Upserts: []Doc{doc("/x/a.md", "apagar")}})
	if err := st.Apply(ctx, Batch{Deletes: []string{"/x/a.md"}}); err != nil {
		t.Fatal(err)
	}
	hits, err := st.Search(ctx, "apagar", SearchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 0 {
		t.Fatalf("documento removido ainda aparece na busca: %+v", hits)
	}
}

func TestTouchUpdatesMetadataOnly(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	st.Apply(ctx, Batch{Upserts: []Doc{doc("/x/a.md", "conteudo")}})
	if err := st.Apply(ctx, Batch{Touches: []Doc{{Path: "/x/a.md", Size: 8, MtimeNS: 99}}}); err != nil {
		t.Fatal(err)
	}

	snap, err := st.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap["/x/a.md"].MtimeNS != 99 {
		t.Fatalf("mtime não atualizado: %+v", snap["/x/a.md"])
	}
	hits, _ := st.Search(ctx, "conteudo", SearchOptions{})
	if len(hits) != 1 {
		t.Fatalf("touch perdeu o conteúdo do índice: %+v", hits)
	}
}
