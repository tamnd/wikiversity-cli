package wikiversity_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tamnd/wikiversity-cli/wikiversity"
)

func newTestClient(ts *httptest.Server) *wikiversity.Client {
	cfg := wikiversity.DefaultConfig()
	cfg.BaseURL = ts.URL
	cfg.Rate = 0
	return wikiversity.NewClient(cfg)
}

func TestGetSendsUserAgent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("request carried no User-Agent")
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	cfg := wikiversity.DefaultConfig()
	cfg.BaseURL = srv.URL
	cfg.Rate = 0
	c := wikiversity.NewClient(cfg)

	// Use Search as a proxy to exercise the GET path.
	// The server returns "ok" which is not valid JSON, so we expect a decode error,
	// but only after the request itself succeeded with a 200.
	_, _ = c.Search(context.Background(), "test", 1)
}

func TestGetRetriesOn503(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		// Return a minimal valid search response on the 3rd hit.
		resp := map[string]any{
			"query": map[string]any{
				"search": []any{},
			},
		}
		b, _ := json.Marshal(resp)
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	cfg := wikiversity.DefaultConfig()
	cfg.BaseURL = srv.URL
	cfg.Rate = 0
	cfg.Retries = 5
	c := wikiversity.NewClient(cfg)

	start := time.Now()
	_, err := c.Search(context.Background(), "test", 1)
	if err != nil {
		t.Fatal(err)
	}
	if hits != 3 {
		t.Errorf("server saw %d hits, want 3", hits)
	}
	if time.Since(start) < 500*time.Millisecond {
		t.Error("retries did not back off")
	}
}

func TestSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"query": map[string]any{
				"search": []any{
					map[string]any{"title": "Machine learning", "snippet": "A field of <b>AI</b>"},
					map[string]any{"title": "Deep learning", "snippet": "Neural networks"},
				},
			},
		}
		b, _ := json.Marshal(resp)
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	c := newTestClient(srv)
	results, err := c.Search(context.Background(), "machine learning", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}
	if results[0].Title != "Machine learning" {
		t.Errorf("title = %q", results[0].Title)
	}
	// HTML tags should be stripped from snippet
	if results[0].Snippet == "" {
		t.Error("snippet should not be empty")
	}
	if results[0].URL == "" {
		t.Error("URL should not be empty")
	}
}

func TestPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"query": map[string]any{
				"pages": []any{
					map[string]any{
						"title": "Calculus",
						"revisions": []any{
							map[string]any{"content": "'''Calculus''' is a branch of [[mathematics]]."},
						},
					},
				},
			},
		}
		b, _ := json.Marshal(resp)
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	c := newTestClient(srv)
	res, err := c.Page(context.Background(), "Calculus")
	if err != nil {
		t.Fatal(err)
	}
	if res.Title != "Calculus" {
		t.Errorf("title = %q", res.Title)
	}
	if res.URL == "" {
		t.Error("URL should not be empty")
	}
}

func TestRandom(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"query": map[string]any{
				"random": []any{
					map[string]any{"title": "Physics"},
					map[string]any{"title": "Chemistry"},
				},
			},
		}
		b, _ := json.Marshal(resp)
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	c := newTestClient(srv)
	results, err := c.Random(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}
	if results[0].Title != "Physics" {
		t.Errorf("title = %q", results[0].Title)
	}
}

func TestListCategory(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"query": map[string]any{
				"categorymembers": []any{
					map[string]any{"title": "Introduction to Programming"},
					map[string]any{"title": "Data Structures"},
				},
			},
		}
		b, _ := json.Marshal(resp)
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	c := newTestClient(srv)
	results, err := c.ListCategory(context.Background(), "Computer_Science", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}
}

func TestSuggest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := []any{
			"calc",
			[]string{"Calculus", "Calculus/Introduction"},
			[]string{"", ""},
			[]string{"https://en.wikiversity.org/wiki/Calculus", "https://en.wikiversity.org/wiki/Calculus/Introduction"},
		}
		b, _ := json.Marshal(resp)
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	c := newTestClient(srv)
	results, err := c.Suggest(context.Background(), "calc", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}
	if results[0].Title != "Calculus" {
		t.Errorf("title = %q", results[0].Title)
	}
	if results[0].URL == "" {
		t.Error("URL should not be empty")
	}
}
