package storage

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"regexp"
	"time"
)

// The stored files leave and come back as a tar stream, one entry per object, for Riwaq Agent's backups: it runs
// "drive objects export" and "drive objects import" in a container of its own beside the store.

// objectKey is the form of every key Drive writes (NewKey); nothing else is read from a stream.
var objectKey = regexp.MustCompile(`^objects/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Total is how much the store holds: the number of objects and their bytes.
func (s *Store) Total(ctx context.Context) (n int, size int64, err error) {
	err = s.Keys(ctx, func(_ string, sz int64, _ time.Time) error {
		n++
		size += sz
		return nil
	})
	return n, size, err
}

// Export writes every object to w. An object deleted while it runs is left out: Drive deletes only what nothing
// refers to any more.
func (s *Store) Export(ctx context.Context, w io.Writer) (n int, size int64, err error) {
	tw := tar.NewWriter(w)
	err = s.Keys(ctx, func(key string, sz int64, changed time.Time) error {
		if !objectKey.MatchString(key) {
			return nil
		}
		o, err := s.Get(ctx, key, "")
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		defer o.Body.Close()
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: key, Size: o.Length, Mode: 0o600, ModTime: changed.UTC()}); err != nil {
			return err
		}
		copied, err := io.Copy(tw, o.Body)
		if err != nil {
			return err
		}
		if copied != o.Length {
			return fmt.Errorf("storage: %s gave %d bytes of %d", key, copied, o.Length)
		}
		n++
		size += copied
		return nil
	})
	if err != nil {
		return n, size, err
	}
	return n, size, tw.Close()
}

// Import puts back every object of r that the store does not hold. Keys are never reused for other contents, so an
// object already held with the same size is the same object.
func (s *Store) Import(ctx context.Context, r io.Reader) (added, kept int, err error) {
	tr := tar.NewReader(r)
	buf := make([]byte, PartSize)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return added, kept, nil
		}
		if err != nil {
			return added, kept, err
		}
		if h.Typeflag != tar.TypeReg || !objectKey.MatchString(h.Name) || h.Size < 0 || h.Size > PartSize*MaxParts {
			return added, kept, fmt.Errorf("storage: refused entry %q", h.Name)
		}
		if got, err := s.Size(ctx, h.Name); err == nil && got == h.Size {
			kept++
			continue // tar.Reader skips the rest of the entry
		} else if err != nil && !errors.Is(err, ErrNotFound) {
			return added, kept, err
		}
		if err := s.putFrom(ctx, h.Name, tr, h.Size, buf); err != nil {
			return added, kept, fmt.Errorf("storage: %s: %w", h.Name, err)
		}
		added++
	}
}

// putFrom stores size bytes of r under key, in parts when it is larger than one, each checked by the store.
func (s *Store) putFrom(ctx context.Context, key string, r io.Reader, size int64, buf []byte) error {
	read := func() ([]byte, []byte, error) {
		n, err := io.ReadFull(r, buf[:min(int64(len(buf)), size)])
		if err != nil {
			return nil, nil, err
		}
		size -= int64(n)
		sum := sha256.Sum256(buf[:n])
		return buf[:n], sum[:], nil
	}
	total := size
	if size <= PartSize {
		data, sum, err := read()
		if err != nil {
			return err
		}
		return s.Put(ctx, key, bytes.NewReader(data), int64(len(data)), sum)
	}
	upload, err := s.Begin(ctx, key)
	if err != nil {
		return err
	}
	var parts []Part
	for n := int32(1); size > 0; n++ {
		data, sum, err := read()
		if err == nil {
			var tag string
			if tag, err = s.Part(ctx, key, upload, n, bytes.NewReader(data), int64(len(data)), sum); err == nil {
				parts = append(parts, Part{N: n, ETag: tag, Sum: sum})
			}
		}
		if err != nil {
			_ = s.Abort(context.WithoutCancel(ctx), key, upload)
			return err
		}
	}
	if err := s.Complete(ctx, key, upload, parts, total); err != nil {
		_ = s.Abort(context.WithoutCancel(ctx), key, upload)
		return err
	}
	return nil
}
