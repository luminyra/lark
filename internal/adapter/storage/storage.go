// Package storage keeps attachments in an S3-compatible bucket with silo, and
// presigns their uploads and downloads.
//
// Whoever holds the address of an upload can use it again until it expires, so
// it is of a pending object. The first message that names the key has lark copy
// that to the key itself, which nobody can write to after that.
package storage

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/silo"
)

// Client is what Storage needs of *silo.Client.
type Client interface {
	PresignPut(key string, size int64, ttl time.Duration, opts silo.PutOptions) (silo.Presigned, error)
	PresignPost(ttl time.Duration, policy silo.PostPolicy) (silo.PostForm, error)
	PresignGet(key string, ttl time.Duration, resp silo.ResponseHeaders) (silo.Presigned, error)
	Head(ctx context.Context, key string) (silo.Info, error)
	Copy(ctx context.Context, dst, src string) (string, error)
	Delete(ctx context.Context, key string) error
	List(ctx context.Context, opts silo.ListOptions) iter.Seq2[silo.Info, error]
}

const (
	// pending is the start of the keys of files that no message names yet. No
	// app has an ID with a space.
	pending = "pending uploads/"
)

// Storage implements chats.Storage.
type Storage struct {
	Client Client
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

// PresignPut signs a PUT of exactly size bytes of contentType, for Store.
func (s Storage) PresignPut(key string, size int64, contentType string) (chats.Upload, error) {
	p, err := s.Client.PresignPut(pending+key, size, ttl(s.UploadTTL), silo.PutOptions{ContentType: contentType})
	if err != nil {
		return chats.Upload{}, err
	}
	return chats.Upload{Key: key, Method: p.Method, URL: p.URL, Headers: p.Header, Expires: p.Expires}, nil
}

// PresignPost signs a form that uploads at most size bytes of contentType
// for Store, for browsers.
func (s Storage) PresignPost(key string, size int64, contentType string) (chats.Upload, error) {
	f, err := s.Client.PresignPost(ttl(s.UploadTTL), silo.PostPolicy{Key: pending + key, ContentType: contentType, MinSize: 1, MaxSize: size})
	if err != nil {
		return chats.Upload{}, err
	}
	return chats.Upload{Key: key, Method: http.MethodPost, URL: f.URL, Fields: f.Fields, Expires: f.Expires}, nil
}

// Stored implements chats.Storage. Files that were uploaded before there were
// pending ones are at their keys already.
func (s Storage) Stored(ctx context.Context, key string) (bool, error) {
	_, err := s.Client.Head(ctx, key)
	if errors.Is(err, silo.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// Store implements chats.Storage.
func (s Storage) Store(ctx context.Context, key string) error {
	if _, err := s.Client.Copy(ctx, key, pending+key); errors.Is(err, silo.ErrNotFound) {
		return chat.ErrNotFound
	} else if err != nil {
		return err
	}
	// What stays, DeletePending deletes.
	_ = s.Client.Delete(ctx, pending+key)
	return nil
}

// DeletePending implements chats.Storage.
func (s Storage) DeletePending(ctx context.Context, before time.Time) (int, error) {
	n := 0
	for o, err := range s.Client.List(ctx, silo.ListOptions{Prefix: pending}) {
		if err != nil {
			return n, err
		}
		if !o.LastModified.Before(before) {
			continue
		}
		if err := s.Client.Delete(ctx, o.Key); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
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
