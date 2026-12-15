package storage

import (
	"net/http"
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
	url, expires, err := s.PresignGet("app/1/x")
	if err != nil || expires.IsZero() || !strings.Contains(url, "X-Amz-Signature") {
		t.Fatalf("get %q, %v", url, err)
	}
	if _, err := s.PresignPut("", 10, ""); err == nil {
		t.Error("empty key")
	}
	if _, err := s.PresignPost("", 10, ""); err == nil {
		t.Error("empty POST key")
	}
	if _, _, err := s.PresignGet(""); err == nil {
		t.Error("empty GET key")
	}
}
