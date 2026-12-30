// Package storagetest is a bucket for tests, with the requests that lark makes
// or presigns. It does not check signatures.
package storagetest

import (
	"cmp"
	"encoding/xml"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Object is what is in the bucket.
type Object struct {
	Body, ContentType string
	Modified          time.Time
}

// Bucket is an S3-compatible bucket called lark.
type Bucket struct {
	URL string

	mu      sync.Mutex
	objects map[string]Object
}

// New serves an empty bucket until the test ends.
func New(t testing.TB) *Bucket {
	t.Helper()
	b := &Bucket{objects: map[string]Object{}}
	srv := httptest.NewServer(b)
	t.Cleanup(srv.Close)
	b.URL = srv.URL
	return b
}

// Put stores an object.
func (b *Bucket) Put(key string, o Object) {
	b.mu.Lock()
	defer b.mu.Unlock()
	o.Modified = cmp.Or(o.Modified, time.Now())
	b.objects[key] = o
}

// Keys returns the keys of the objects in order.
func (b *Bucket) Keys() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Sorted(maps.Keys(b.objects))
}

// Get returns an object.
func (b *Bucket) Get(key string) (Object, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	o, ok := b.objects[key]
	return o, ok
}

func (b *Bucket) delete(key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.objects, key)
}

func (b *Bucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/lark"), "/")
	from := r.Header.Get("X-Amz-Copy-Source")
	switch {
	case r.Method == http.MethodGet && key == "":
		b.list(w, r.URL.Query().Get("prefix"))
	case r.Method == http.MethodPut && from != "":
		from, _ = url.PathUnescape(from)
		o, ok := b.Get(strings.TrimPrefix(strings.TrimPrefix(from, "/"), "lark/"))
		if !ok {
			missing(w)
			return
		}
		o.Modified = time.Time{}
		b.Put(key, o)
		_, _ = io.WriteString(w, "<CopyObjectResult><ETag>x</ETag></CopyObjectResult>")
	case r.Method == http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		b.Put(key, Object{Body: string(body), ContentType: r.Header.Get("Content-Type")})
	case r.Method == http.MethodDelete:
		b.delete(key)
		w.WriteHeader(http.StatusNoContent)
	default:
		o, ok := b.Get(key)
		if !ok {
			missing(w)
			return
		}
		w.Header().Set("Content-Type", cmp.Or(r.URL.Query().Get("response-content-type"), o.ContentType))
		w.Header().Set("Content-Disposition", r.URL.Query().Get("response-content-disposition"))
		w.Header().Set("Last-Modified", o.Modified.UTC().Format(http.TimeFormat))
		_, _ = io.WriteString(w, o.Body)
	}
}

func missing(w http.ResponseWriter) {
	w.WriteHeader(http.StatusNotFound)
	_, _ = io.WriteString(w, "<Error><Code>NoSuchKey</Code></Error>")
}

func (b *Bucket) list(w http.ResponseWriter, prefix string) {
	type content struct {
		Key, LastModified string
		Size              int
	}
	out := struct {
		XMLName  xml.Name `xml:"ListBucketResult"`
		Contents []content
	}{}
	for _, key := range b.Keys() {
		if o, ok := b.Get(key); ok && strings.HasPrefix(key, prefix) {
			out.Contents = append(out.Contents, content{key, o.Modified.UTC().Format(time.RFC3339), len(o.Body)})
		}
	}
	_ = xml.NewEncoder(w).Encode(out)
}
