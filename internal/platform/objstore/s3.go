package objstore

import (
	"context"
	"fmt"
	"gocloud.dev/blob"
	_ "gocloud.dev/blob/s3blob"
	"io"
	"strings"
	"time"
)

type s3Store struct {
	bk        *blob.Bucket
	ttl       time.Duration
	publicURL string // public access URL prefix
}

func OpenS3(ctx context.Context, c Config) (Store, error) {
	u := buildS3URL(c)
	bk, err := blob.OpenBucket(ctx, u)
	if err != nil {
		return nil, err
	}
	ttl := c.SignedURLTTL
	if ttl == 0 {
		ttl = 15 * time.Minute
	}
	return &s3Store{
		bk:        bk,
		ttl:       ttl,
		publicURL: c.PublicURL,
	}, nil
}

func (s *s3Store) Put(ctx context.Context, key string, r ReadSeeker, _ int64, contentType string) error {
	key = sanitizeKey(key)

	// if the key contains a path, make sure all parent directories are created (so they show up correctly in List)
	if strings.Contains(key, "/") {
		dir := key[:strings.LastIndex(key, "/")]
		if dir != "" {
			// create a marker object for each directory level
			parts := strings.Split(dir, "/")
			for i := range parts {
				prefix := strings.Join(parts[:i+1], "/") + "/"
				// try to create the directory marker, ignoring errors (it may already exist)
				w, err := s.bk.NewWriter(ctx, prefix, &blob.WriterOptions{})
				if err == nil {
					_ = w.Close()
				}
			}
		}
	}

	w, err := s.bk.NewWriter(ctx, key, &blob.WriterOptions{ContentType: contentType})
	if err != nil {
		return err
	}
	defer func() { _ = w.Close() }()
	if _, err := io.Copy(w, r); err != nil {
		return err
	}
	return w.Close()
}

// Get returns a reader for the object content (gocloud Reader, with
// ContentType/Size metadata capabilities). Returns a gcerrors.NotFound-class
// error when the object does not exist.
func (s *s3Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	return s.bk.NewReader(ctx, sanitizeKey(key), nil)
}

func (s *s3Store) SignedURL(ctx context.Context, key string, method string, expiry time.Duration) (string, error) {
	key = sanitizeKey(key)

	// if PublicURL is configured, return the public access URL (unsigned)
	if s.publicURL != "" {
		return strings.TrimRight(s.publicURL, "/") + "/" + key, nil
	}

	// otherwise return a signed URL
	if expiry <= 0 {
		expiry = s.ttl
	}
	return s.bk.SignedURL(ctx, key, &blob.SignedURLOptions{Method: method, Expiry: expiry})
}

func (s *s3Store) Delete(ctx context.Context, key string) error {
	// sanitizeKey strips the trailing slash (Clean semantics): a directory
	// key's trailing slash must be recorded first, otherwise the recursive
	// prefix-delete branch is unreachable (historic bug: Delete("dir/")
	// actually deleted "dir").
	isDir := strings.HasSuffix(strings.TrimSpace(key), "/")
	key = sanitizeKey(key)

	// if it is a folder (ending with /), recursively delete all objects
	if isDir {
		prefix := key + "/"
		// list all objects starting with the prefix
		iter := s.bk.List(&blob.ListOptions{
			Prefix: prefix,
		})

		// delete all objects
		for {
			obj, err := iter.Next(ctx)
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}

			// skip the folder marker itself
			if obj.Key == prefix {
				continue
			}

			if err := s.bk.Delete(ctx, obj.Key); err != nil {
				return err
			}
		}

		// delete the folder marker itself
		return s.bk.Delete(ctx, prefix)
	}

	// delete a single file
	return s.bk.Delete(ctx, key)
}

func (s *s3Store) List(ctx context.Context, prefix, marker, delimiter string, limit int) (ListResult, error) {
	result := ListResult{
		Objects:  make([]ObjectInfo, 0),
		Prefixes: make([]string, 0),
	}

	// build List options
	opts := &blob.ListOptions{
		Prefix:    prefix,
		Delimiter: delimiter,
	}

	// use gocloud's List method
	iter := s.bk.List(opts)

	count := 0
	for {
		obj, err := iter.Next(ctx)
		if err == io.EOF {
			break
		}
		if err != nil {
			return ListResult{}, err
		}

		// skip objects at or before the marker (for pagination)
		if marker != "" && obj.Key <= marker {
			continue
		}

		// check whether the limit is reached
		if limit > 0 && count >= limit {
			result.IsTruncated = true
			if len(result.Objects) > 0 {
				result.NextMarker = result.Objects[len(result.Objects)-1].Key
			}
			break
		}

		// if it is a prefix (directory), add it to the prefix list
		if obj.IsDir {
			result.Prefixes = append(result.Prefixes, obj.Key)
		} else {
			// add object info
			// note: gocloud blob.ListObject has no ETag field; we use MD5 or leave it empty
			result.Objects = append(result.Objects, ObjectInfo{
				Key:          obj.Key,
				Size:         obj.Size,
				LastModified: obj.ModTime,
				ETag:         "", // gocloud does not provide ETag directly
			})
			count++
		}
	}

	return result, nil
}

func (s *s3Store) CreatePrefix(ctx context.Context, prefix string) error {
	prefix = sanitizeKey(prefix)
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	// S3 represents a directory by creating an empty object ending with /
	w, err := s.bk.NewWriter(ctx, prefix, &blob.WriterOptions{})
	if err != nil {
		return err
	}
	return w.Close()
}

func (s *s3Store) RenamePrefix(ctx context.Context, oldPrefix, newPrefix string) error {
	oldPrefix = sanitizeKey(oldPrefix)
	newPrefix = sanitizeKey(newPrefix)

	if !strings.HasSuffix(oldPrefix, "/") {
		oldPrefix += "/"
	}
	if !strings.HasSuffix(newPrefix, "/") {
		newPrefix += "/"
	}

	// list all objects that need renaming
	result, err := s.List(ctx, oldPrefix, "", "", 0)
	if err != nil {
		return fmt.Errorf("failed to list objects: %w", err)
	}

	// copy all objects to the new prefix
	for _, obj := range result.Objects {
		oldKey := obj.Key
		newKey := strings.Replace(oldKey, oldPrefix, newPrefix, 1)

		// read the old object
		r, err := s.bk.NewReader(ctx, oldKey, nil)
		if err != nil {
			return fmt.Errorf("failed to read object %s: %w", oldKey, err)
		}

		// write the new object
		w, err := s.bk.NewWriter(ctx, newKey, &blob.WriterOptions{
			ContentType: r.ContentType(),
		})
		if err != nil {
			_ = r.Close()
			return fmt.Errorf("failed to create writer for %s: %w", newKey, err)
		}

		_, err = io.Copy(w, r)
		_ = r.Close()
		if err != nil {
			_ = w.Close()
			return fmt.Errorf("failed to copy object %s to %s: %w", oldKey, newKey, err)
		}

		if err := w.Close(); err != nil {
			return fmt.Errorf("failed to write object %s: %w", newKey, err)
		}

		// delete the old object
		if err := s.Delete(ctx, oldKey); err != nil {
			return fmt.Errorf("failed to delete old object %s: %w", oldKey, err)
		}
	}

	return nil
}
