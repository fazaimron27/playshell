package source

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fazaimron27/playshell/internal/config"
)

const testVideoURL = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"

func TestOEmbedFetchReturnsTitleAndAuthor(t *testing.T) {
	params := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		params <- r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"title":       "Never Gonna Give You Up",
			"author_name": "Rick Astley",
		})
	}))
	defer srv.Close()

	store := &OEmbed{client: srv.Client(), endpoint: srv.URL, timeout: 5 * time.Second}
	title, author, err := store.Fetch(context.Background(), testVideoURL)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if title != "Never Gonna Give You Up" || author != "Rick Astley" {
		t.Errorf("Fetch = (%q, %q), want (%q, %q)",
			title, author, "Never Gonna Give You Up", "Rick Astley")
	}
	got := <-params
	if got == "" {
		t.Error("oEmbed endpoint was not called")
	}
	for _, want := range []string{"format=json", "url="} {
		if !strings.Contains(got, want) {
			t.Errorf("oEmbed request %q missing %q", got, want)
		}
	}
}

func TestOEmbedFetchTimeoutReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	store := &OEmbed{client: srv.Client(), endpoint: srv.URL, timeout: 50 * time.Millisecond}

	type result struct {
		title, author string
		err           error
	}
	done := make(chan result, 1)
	go func() {
		title, author, err := store.Fetch(context.Background(), testVideoURL)
		done <- result{title, author, err}
	}()

	select {
	case res := <-done:
		if res.err == nil {
			t.Error("Fetch err = nil, want a timeout error")
		} else if !errors.Is(res.err, context.DeadlineExceeded) {
			t.Errorf("Fetch err = %v, want context.DeadlineExceeded", res.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Fetch hung past its configured timeout")
	}
}

func TestOEmbedFetchHonorsCallerDeadline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// The store's own timeout is generous; the caller's context is not.
	store := &OEmbed{client: srv.Client(), endpoint: srv.URL, timeout: 5 * time.Second}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	if _, _, err := store.Fetch(ctx, testVideoURL); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Fetch err = %v, want context.DeadlineExceeded from the caller's deadline", err)
	}
}

func TestOEmbedFetchNon200ReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer srv.Close()

	store := &OEmbed{client: srv.Client(), endpoint: srv.URL, timeout: 5 * time.Second}
	_, _, err := store.Fetch(context.Background(), testVideoURL)
	if err == nil {
		t.Fatal("Fetch err = nil, want an error for a 404 response")
	}
	if !strings.Contains(err.Error(), "404") {
		t.Errorf("Fetch err = %v, want the status named in the message", err)
	}
}

func TestOEmbedFetchRejectsNonYouTubeURL(t *testing.T) {
	hits := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits <- struct{}{}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	store := &OEmbed{client: srv.Client(), endpoint: srv.URL, timeout: 5 * time.Second}
	if _, _, err := store.Fetch(context.Background(), "https://example.com/watch?v=abc"); err == nil {
		t.Error("Fetch err = nil, want an error for a non-YouTube URL")
	}
	select {
	case <-hits:
		t.Error("oEmbed was called for an invalid URL")
	default:
	}
}

func TestOEmbedFetchFallsBackToDefaults(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	store := &OEmbed{client: srv.Client(), endpoint: srv.URL, timeout: 5 * time.Second}
	title, author, err := store.Fetch(context.Background(), testVideoURL)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if title != testVideoURL {
		t.Errorf("title = %q, want the URL as fallback", title)
	}
	if author != "Unknown" {
		t.Errorf("author = %q, want %q", author, "Unknown")
	}
}

func TestNewOEmbedUsesConfiguredDefaults(t *testing.T) {
	store := NewOEmbed(nil, config.Settings{})
	oembed, ok := store.(*OEmbed)
	if !ok {
		t.Fatalf("NewOEmbed returned %T, want *OEmbed", store)
	}
	if oembed.endpoint != oembedEndpoint {
		t.Errorf("endpoint = %q, want %q", oembed.endpoint, oembedEndpoint)
	}
	want := time.Duration(config.DefaultSettings().OembedTimeoutMs) * time.Millisecond
	if oembed.timeout != want {
		t.Errorf("timeout = %v, want %v from config's oembed_timeout_ms default", oembed.timeout, want)
	}
}

func TestNewOEmbedHonorsUserSettings(t *testing.T) {
	settings := config.DefaultSettings()
	settings.OembedTimeoutMs = 1500

	store := NewOEmbed(nil, settings)
	oembed := store.(*OEmbed)
	if want := 1500 * time.Millisecond; oembed.timeout != want {
		t.Errorf("timeout = %v, want the configured %v", oembed.timeout, want)
	}
}

func TestOEmbedFetchKeepsPresentEmptyFields(t *testing.T) {
	// playmark's Map.get defaults only when the key is absent; a present empty
	// value is kept as-is.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"title":"","author_name":""}`))
	}))
	defer srv.Close()

	store := &OEmbed{client: srv.Client(), endpoint: srv.URL, timeout: 5 * time.Second}
	title, author, err := store.Fetch(context.Background(), testVideoURL)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if title != "" || author != "" {
		t.Errorf("Fetch = (%q, %q), want present empty values kept", title, author)
	}
}
