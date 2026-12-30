package storage

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/luminyra/silo"
)

func TestStorage(t *testing.T) {
	client, err := silo.New(silo.Config{Endpoint: "http://127.0.0.1:9000", Bucket: "bucket", AccessKeyID: "k", SecretAccessKey: "s"})
	if err != nil {
		t.Fatal(err)
	}
	s := Storage{Client: client}
	put, err := s.PresignPut("app/1/x", 10, "image/png")
	if err != nil || put.Method != http.MethodPut || !strings.Contains(put.URL, "/bucket/app/1/x") {
		t.Fatalf("put %+v, %v", put, err)
	}
	post, err := s.PresignPost("app/1/y", 10, "image/png")
	if err != nil || post.Method != http.MethodPost || post.Fields["key"] != "app/1/y" {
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
	if _, err := s.PresignPut("", 10, ""); err == nil {
		t.Error("empty key")
	}
	if _, err := s.PresignPost("", 10, ""); err == nil {
		t.Error("empty POST key")
	}
	if _, _, err := s.PresignGet("", ""); err == nil {
		t.Error("empty GET key")
	}
}
