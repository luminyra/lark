package storage

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/lark/internal/adapter/storage/storagetest"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/silo"
)

func TestStorage(t *testing.T) {
	client, err := silo.New(silo.Config{Endpoint: "http://127.0.0.1:9000", Bucket: "bucket", AccessKeyID: "k", SecretAccessKey: "s"})
	if err != nil {
		t.Fatal(err)
	}
	s := Storage{Client: client}
	put, err := s.PresignPut("app/1/x", 10, "image/png")
	if err != nil || put.Method != http.MethodPut || !strings.Contains(put.URL, "/bucket/pending%20uploads/app/1/x") {
		t.Fatalf("put %+v, %v", put, err)
	}
	post, err := s.PresignPost("app/1/y", 10, "image/png")
	if err != nil || post.Method != http.MethodPost || post.Key != "app/1/y" || post.Fields["key"] != "pending uploads/app/1/y" {
		t.Fatalf("post %+v, %v", post, err)
	}
	// What a browser may not show it saves, whatever the bucket or the sender
	// say that it is.
	for claimed, want := range map[string][2]string{
		"image/png": {"image/png", "inline"}, "Video/MP4": {"video/mp4", "inline"}, "": {"application/octet-stream", "attachment"},
		"application/pdf": {"application/octet-stream", "attachment"}, "text/html": {"application/octet-stream", "attachment"},
		"image/svg+xml": {"application/octet-stream", "attachment"}, "image/png, text/html": {"application/octet-stream", "attachment"},
	} {
		address, expires, err := s.PresignGet("app/1/x", claimed)
		if err != nil || expires.IsZero() || !strings.Contains(address, "X-Amz-Signature") {
			t.Fatalf("get %q, %v", address, err)
		}
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		if got := [2]string{u.Query().Get("response-content-type"), u.Query().Get("response-content-disposition")}; got != want {
			t.Errorf("%q is served as %q, want %q", claimed, got, want)
		}
	}
	long := strings.Repeat("x", 1025)
	if _, err := s.PresignPut(long, 10, ""); err == nil {
		t.Error("too long a key")
	}
	if _, err := s.PresignPost(long, 10, ""); err == nil {
		t.Error("too long a POST key")
	}
	if _, _, err := s.PresignGet(long, ""); err == nil {
		t.Error("too long a GET key")
	}
}

// TestStoreOnce keeps the file that was there when a message first named it,
// though its uploader can still write to the address they were given.
func TestStoreOnce(t *testing.T) {
	b := storagetest.New(t)
	client, err := silo.New(silo.Config{Endpoint: b.URL, Bucket: "lark", AccessKeyID: "k", SecretAccessKey: "s"})
	if err != nil {
		t.Fatal(err)
	}
	s, ctx := Storage{Client: client}, t.Context()
	const key = "app/1/x"
	if err := s.Store(ctx, key); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("store nothing: %v", err)
	}
	put, err := s.PresignPut(key, 3, "image/png")
	if err != nil || put.Key != key {
		t.Fatal(put, err)
	}
	upload := func(body string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, put.Method, put.URL, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "image/png")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}
	upload("one")
	if _, ok := b.Get(key); ok {
		t.Fatal("the upload writes to the key itself")
	}
	if ok, err := s.Stored(ctx, key); ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := s.Store(ctx, key); err != nil {
		t.Fatal(err)
	}
	upload("two")
	if ok, err := s.Stored(ctx, key); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if o, _ := b.Get(key); o.Body != "one" || o.ContentType != "image/png" {
		t.Fatalf("stored %+v", o)
	}

	// What nobody names goes, and only that.
	old := time.Now().Add(-time.Hour)
	b.Put("app/1/old", storagetest.Object{Modified: old})
	b.Put(pending+"app/1/old", storagetest.Object{Modified: old})
	if n, err := s.DeletePending(ctx, time.Now().Add(-time.Minute)); err != nil || n != 1 {
		t.Fatalf("deleted %d, %v", n, err)
	}
	if got, want := b.Keys(), []string{"app/1/old", key, pending + key}; !slices.Equal(got, want) {
		t.Fatalf("left %q, want %q", got, want)
	}
}
