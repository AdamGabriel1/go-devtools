package httpc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGetBasic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	c := New(5 * time.Second)
	res := c.Do(context.Background(), "GET", srv.URL, nil, nil)

	if res.Err != nil {
		t.Fatalf("erro inesperado: %v", res.Err)
	}
	if res.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", res.StatusCode)
	}
	if string(res.Body) != `{"ok":true}` {
		t.Errorf("body = %q", string(res.Body))
	}
	if res.Headers.Get("Content-Type") != "application/json" {
		t.Errorf("Content-Type = %q", http.Header(res.Headers).Get("Content-Type"))
	}
	if res.DurationMS < 0 {
		t.Errorf("duração negativa: %d", res.DurationMS)
	}
	if res.SizeBytes != int64(len(`{"ok":true}`)) {
		t.Errorf("SizeBytes = %d", res.SizeBytes)
	}
}

func TestPostBodyAndHeader(t *testing.T) {
	var gotBody, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		b := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(b)
		gotBody = string(b)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	c := New(5 * time.Second)
	res := c.Do(context.Background(), "POST", srv.URL,
		map[string]string{"Authorization": "Bearer xpto"}, []byte(`{"a":1}`))

	if res.Err != nil {
		t.Fatalf("erro inesperado: %v", res.Err)
	}
	if res.StatusCode != http.StatusCreated {
		t.Errorf("status = %d, want 201", res.StatusCode)
	}
	if gotAuth != "Bearer xpto" {
		t.Errorf("Authorization recebido = %q", gotAuth)
	}
	if gotBody != `{"a":1}` {
		t.Errorf("body recebido = %q", gotBody)
	}
}

func TestInvalidInputs(t *testing.T) {
	c := New(1 * time.Second)
	cases := []struct {
		method, url string
		wantErr     string
	}{
		{"TRACE", "http://example.com", "método não suportado"},
		{"GET", "ftp://example.com/x", "esquema não suportado"},
		{"GET", "not-a-url", "esquema não suportado"},
	}
	for _, tc := range cases {
		res := c.Do(context.Background(), tc.method, tc.url, nil, nil)
		if res.Err == nil || !strings.Contains(res.Err.Error(), tc.wantErr) {
			t.Errorf("Do(%s,%s): err = %v, want contendo %q", tc.method, tc.url, res.Err, tc.wantErr)
		}
		if res != nil && res.StatusCode != 0 {
			t.Errorf("esperava StatusCode 0 para entrada inválida, got %d", res.StatusCode)
		}
	}
}

func TestCancelation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
	}))
	defer srv.Close()

	c := New(10 * time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	res := c.Do(ctx, "GET", srv.URL, nil, nil)
	elapsed := time.Since(start)

	if res.Err == nil || !strings.Contains(res.Err.Error(), "cancelada") {
		t.Errorf("esperava erro de cancelamento, got %v", res.Err)
	}
	if elapsed > time.Second {
		t.Errorf("cancelamento demorou: %s", elapsed)
	}
}

func TestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
	}))
	defer srv.Close()

	c := New(200 * time.Millisecond)
	res := c.Do(context.Background(), "GET", srv.URL, nil, nil)
	if res.Err == nil || !strings.Contains(res.Err.Error(), "timeout") {
		t.Errorf("esperava erro de timeout, got %v", res.Err)
	}
}

func TestLargeResponseTruncated(t *testing.T) {
	payload := strings.Repeat("a", 25<<20) // 25 MB > MaxBodyBytes (20 MB)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()

	c := New(30 * time.Second)
	res := c.Do(context.Background(), "GET", srv.URL, nil, nil)
	if !res.Truncated {
		t.Error("esperava Truncated=true")
	}
	if res.Err == nil || !errors.Is(res.Err, ErrTooLarge) {
		t.Errorf("esperava ErrTooLarge, got %v", res.Err)
	}
	if res.SizeBytes != MaxBodyBytes {
		t.Errorf("SizeBytes = %d, want %d", res.SizeBytes, MaxBodyBytes)
	}
}

func TestValidateMethod(t *testing.T) {
	for _, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE", " get "} {
		if !ValidateMethod(m) {
			t.Errorf("ValidateMethod(%q) = false, want true", m)
		}
	}
	for _, m := range []string{"TRACE", "CONNECT", ""} {
		if ValidateMethod(m) {
			t.Errorf("ValidateMethod(%q) = true, want false", m)
		}
	}
}
