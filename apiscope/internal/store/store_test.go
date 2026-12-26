package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func openTestDB(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestInsertAndGetHistory(t *testing.T) {
	s := openTestDB(t)

	id, err := s.InsertHistory(HistoryEntry{
		TS:          time.Now(),
		Method:      "GET",
		URL:         "https://api.example.com/users",
		Status:      200,
		DurationMS:  42,
		SizeBytes:   1234,
		BodyPreview: `{"users":[...]}`,
		Body:        `{"users":[]}`,
		HeadersJSON: `{"Content-Type":["application/json"]}`,
	})
	if err != nil {
		t.Fatalf("InsertHistory: %v", err)
	}
	if id <= 0 {
		t.Fatalf("id inválido: %d", id)
	}

	h, err := s.GetHistory(id)
	if err != nil {
		t.Fatalf("GetHistory: %v", err)
	}
	if h.Method != "GET" || h.URL != "https://api.example.com/users" ||
		h.Status != 200 || h.DurationMS != 42 || h.Body != `{"users":[]}` {
		t.Errorf("entrada divergente: %+v", h)
	}
}

func TestGetHistoryNotFound(t *testing.T) {
	s := openTestDB(t)
	_, err := s.GetHistory(9999)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("esperava ErrNotFound, got %v", err)
	}
}

func TestListHistoryOrder(t *testing.T) {
	s := openTestDB(t)
	base := time.Now()
	for i := 0; i < 3; i++ {
		if _, err := s.InsertHistory(HistoryEntry{
			TS:     base.Add(time.Duration(i) * time.Minute),
			Method: "GET",
			URL:    "https://example.com/" + string(rune('a'+i)),
		}); err != nil {
			t.Fatalf("InsertHistory %d: %v", i, err)
		}
	}
	list, err := s.ListHistory(10)
	if err != nil {
		t.Fatalf("ListHistory: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("len = %d, want 3", len(list))
	}
	// Mais recente primeiro.
	if list[0].URL != "https://example.com/c" {
		t.Errorf("primeira entrada = %s, want /c (mais recente)", list[0].URL)
	}
}

func TestCollectionsRoundTrip(t *testing.T) {
	s := openTestDB(t)

	id, err := s.InsertCollection(Collection{
		Name:        "favoritos",
		Method:      "POST",
		URL:         "https://api.example.com/orders",
		HeadersJSON: `{"Authorization":["Bearer t"]}`,
		Body:        `{"item":1}`,
	})
	if err != nil {
		t.Fatalf("InsertCollection: %v", err)
	}

	c, err := s.GetCollection(id)
	if err != nil {
		t.Fatalf("GetCollection: %v", err)
	}
	if c.Name != "favoritos" || c.Method != "POST" || c.Body != `{"item":1}` {
		t.Errorf("coleção divergente: %+v", c)
	}

	list, err := s.ListCollections()
	if err != nil {
		t.Fatalf("ListCollections: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("len = %d, want 1", len(list))
	}

	if err := s.DeleteCollection(id); err != nil {
		t.Fatalf("DeleteCollection: %v", err)
	}
	if err := s.DeleteCollection(id); !errors.Is(err, ErrNotFound) {
		t.Errorf("segunda remoção esperava ErrNotFound, got %v", err)
	}
	list, _ = s.ListCollections()
	if len(list) != 0 {
		t.Errorf("esperava lista vazia, got %d itens", len(list))
	}
}

func TestWALMode(t *testing.T) {
	s := openTestDB(t)
	var mode string
	if err := s.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, want wal", mode)
	}
}
