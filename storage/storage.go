// Package storage keeps files: on the local disk (development, or a mounted volume), in an S3 bucket (Railway
// Buckets, AWS, R2, MinIO…) or in memory (tests). Private files are reached through temporary URLs: presigned by S3,
// or signed by the app and served by it for the local disk.
//
//	err := a.Storage.Put(ctx, "providers/42/licence.pdf", file, storage.PutOptions{ContentType: "application/pdf"})
//	url, err := a.Storage.TemporaryURL(ctx, "providers/42/licence.pdf", 10*time.Minute, storage.URLOptions{Download: "licence.pdf"})
package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path"
	"strings"
	"time"
)

// ErrNotFound is returned by Get for a missing file.
var ErrNotFound = errors.New("storage: file not found")

// PutOptions describe a stored file.
type PutOptions struct {
	ContentType string // default: from the extension
}

// URLOptions shape a temporary URL's response.
type URLOptions struct {
	Download string // a file name: served as an attachment with that name ("" = inline)
}

// Disk stores files under slash-separated paths ("providers/42/licence.pdf").
type Disk interface {
	Put(ctx context.Context, path string, r io.Reader, o PutOptions) error
	Get(ctx context.Context, path string) (io.ReadCloser, error)
	Exists(ctx context.Context, path string) (bool, error)
	Delete(ctx context.Context, path string) error // no error when missing
	// TemporaryURL lets whoever has the URL read the file until ttl has passed.
	TemporaryURL(ctx context.Context, path string, ttl time.Duration, o URLOptions) (string, error)
}

// Clean checks and normalizes a path: relative, slash-separated, without "..", "." or empty segments.
func Clean(p string) (string, error) {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || strings.ContainsRune(p, 0) {
		return "", errors.New("storage: invalid path " + p)
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", errors.New("storage: invalid path " + p)
		}
	}
	return path.Clean(p), nil
}

// PutBytes stores b.
func PutBytes(ctx context.Context, d Disk, path string, b []byte, o PutOptions) error {
	return d.Put(ctx, path, bytes.NewReader(b), o)
}

// ReadAll reads a whole file.
func ReadAll(ctx context.Context, d Disk, path string) ([]byte, error) {
	rc, err := d.Get(ctx, path)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}
