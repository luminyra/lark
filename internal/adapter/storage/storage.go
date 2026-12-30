// Package storage presigns the uploads and downloads of attachments in an
// S3-compatible bucket with silo.
package storage

import (
	"net/http"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/silo"
)

// Presigner signs requests, as *silo.Client does.
type Presigner interface {
	PresignPut(key string, size int64, ttl time.Duration, opts silo.PutOptions) (silo.Presigned, error)
	PresignPost(ttl time.Duration, policy silo.PostPolicy) (silo.PostForm, error)
	PresignGet(key string, ttl time.Duration, resp silo.ResponseHeaders) (silo.Presigned, error)
}

// Storage implements chats.Storage.
type Storage struct {
	Client Presigner
	// UploadTTL and DownloadTTL are how long presigned requests last. Zero
	// means silo.DefaultExpiry.
	UploadTTL, DownloadTTL time.Duration
}

var _ chats.Storage = Storage{}

func ttl(d time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return silo.DefaultExpiry
}

// PresignPut signs a PUT of exactly size bytes of contentType.
func (s Storage) PresignPut(key string, size int64, contentType string) (chats.Upload, error) {
	p, err := s.Client.PresignPut(key, size, ttl(s.UploadTTL), silo.PutOptions{ContentType: contentType})
	if err != nil {
		return chats.Upload{}, err
	}
	return chats.Upload{Key: key, Method: p.Method, URL: p.URL, Headers: p.Header, Expires: p.Expires}, nil
}

// PresignPost signs a form that uploads at most size bytes of contentType
// to key, for browsers.
func (s Storage) PresignPost(key string, size int64, contentType string) (chats.Upload, error) {
	f, err := s.Client.PresignPost(ttl(s.UploadTTL), silo.PostPolicy{Key: key, ContentType: contentType, MinSize: 1, MaxSize: size})
	if err != nil {
		return chats.Upload{}, err
	}
	return chats.Upload{Key: key, Method: http.MethodPost, URL: f.URL, Fields: f.Fields, Expires: f.Expires}, nil
}

// PresignGet signs a download whose response has contentType, whatever the
// bucket recorded, when a browser may show it, and otherwise has it saved.
func (s Storage) PresignGet(key, contentType string) (string, time.Time, error) {
	headers := silo.ResponseHeaders{ContentType: "application/octet-stream", ContentDisposition: "attachment"}
	if t, ok := chat.Shown(contentType); ok {
		headers = silo.ResponseHeaders{ContentType: t, ContentDisposition: "inline"}
	}
	p, err := s.Client.PresignGet(key, ttl(s.DownloadTTL), headers)
	if err != nil {
		return "", time.Time{}, err
	}
	return p.URL, p.Expires, nil
}
