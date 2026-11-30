package objstore

import (
	"context"
	"fmt"
	oss "github.com/aliyun/aliyun-oss-go-sdk/oss"
	"io"
	"strings"
	"time"
)

type ossStore struct {
	bk        *oss.Bucket
	ttl       time.Duration
	publicURL string // public access URL prefix
}

func OpenOSS(_ context.Context, c Config) (Store, error) {
	cli, err := oss.New(c.Endpoint, c.AccessKey, c.SecretKey)
	if err != nil {
		return nil, err
	}
	bk, err := cli.Bucket(c.Bucket)
	if err != nil {
		return nil, err
	}
	ttl := c.SignedURLTTL
	if ttl == 0 {
		ttl = 15 * time.Minute
	}
	return &ossStore{
		bk:        bk,
		ttl:       ttl,
		publicURL: c.PublicURL,
	}, nil
}

func (s *ossStore) Put(_ context.Context, key string, r ReadSeeker, _ int64, contentType string) error {
	key = sanitizeKey(key)

	// If the key contains a path, make sure all parent directories are created
	// (so they display correctly in List)
	if strings.Contains(key, "/") {
		dir := key[:strings.LastIndex(key, "/")]
		if dir != "" {
			// create a marker object for each directory level
			parts := strings.Split(dir, "/")
			for i := range parts {
				prefix := strings.Join(parts[:i+1], "/") + "/"
				// try to create the directory marker (error ignored if it already exists)
				_ = s.bk.PutObject(prefix, strings.NewReader(""))
			}
		}
	}

	opts := []oss.Option{}
	if contentType != "" {
		opts = append(opts, oss.ContentType(contentType))
	}
	return s.bk.PutObject(key, r, opts...)
}

// Get returns a reader over the object content (pass-through to the OSS SDK GetObject). Returns the SDK error when the object does not exist.
func (s *ossStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	return s.bk.GetObject(sanitizeKey(key))
}

func (s *ossStore) SignedURL(_ context.Context, key string, method string, expiry time.Duration) (string, error) {
	key = sanitizeKey(key)

	// If PublicURL is configured, return the public access URL (unsigned)
	if s.publicURL != "" {
		return strings.TrimRight(s.publicURL, "/") + "/" + key, nil
	}

	// otherwise return a signed URL
	if expiry <= 0 {
		expiry = s.ttl
	}
	sec := int64(expiry / time.Second)
	var httpMethod oss.HTTPMethod
	switch method {
	case "PUT":
		httpMethod = oss.HTTPPut
	case "DELETE":
		httpMethod = oss.HTTPDelete
	case "GET", "":
		httpMethod = oss.HTTPGet
	default:
		return "", fmt.Errorf("unsupported method: %s", method)
	}
	return s.bk.SignURL(key, httpMethod, sec)
}

func (s *ossStore) Delete(_ context.Context, key string) error {
	key = sanitizeDeleteKeyFn(key)

	// For a folder (suffix "/"), all objects under it must be deleted
	if strings.HasSuffix(key, "/") {
		// list all objects with this prefix
		lor, err := s.bk.ListObjects(oss.Prefix(key), oss.MaxKeys(1000))
		if err != nil {
			return err
		}

		// delete all objects
		for _, obj := range lor.Objects {
			// skip the folder marker itself
			if obj.Key == key {
				continue
			}

			if err := s.bk.DeleteObject(obj.Key); err != nil {
				return err
			}
		}
	}

	// delete the folder marker itself, or the single file
	return s.bk.DeleteObject(key)
}

func (s *ossStore) List(_ context.Context, prefix, marker, delimiter string, limit int) (ListResult, error) {
	result := ListResult{
		Objects:  make([]ObjectInfo, 0),
		Prefixes: make([]string, 0),
	}

	// build the List options
	opts := []oss.Option{
		oss.Prefix(prefix),
		oss.Marker(marker),
		oss.MaxKeys(limit),
	}
	if delimiter != "" {
		opts = append(opts, oss.Delimiter(delimiter))
	}

	// call OSS ListObjects
	lor, err := s.bk.ListObjects(opts...)
	if err != nil {
		return ListResult{}, err
	}

	// handle prefixes (directories)
	result.Prefixes = append(result.Prefixes, lor.CommonPrefixes...)

	// handle objects
	for _, obj := range lor.Objects {
		result.Objects = append(result.Objects, ObjectInfo{
			Key:          obj.Key,
			Size:         obj.Size,
			LastModified: obj.LastModified,
			ETag:         obj.ETag,
		})
	}

	// set pagination info
	result.IsTruncated = lor.IsTruncated
	result.NextMarker = lor.NextMarker

	return result, nil
}

func (s *ossStore) CreatePrefix(_ context.Context, prefix string) error {
	prefix = sanitizeKey(prefix)
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	// OSS represents a directory by creating an empty object whose key ends with /
	return s.bk.PutObject(prefix, strings.NewReader(""))
}

func (s *ossStore) RenamePrefix(_ context.Context, oldPrefix, newPrefix string) error {
	oldPrefix = sanitizeKey(oldPrefix)
	newPrefix = sanitizeKey(newPrefix)

	if !strings.HasSuffix(oldPrefix, "/") {
		oldPrefix += "/"
	}
	if !strings.HasSuffix(newPrefix, "/") {
		newPrefix += "/"
	}

	// list all objects that need renaming
	result, err := s.List(context.Background(), oldPrefix, "", "", 0)
	if err != nil {
		return fmt.Errorf("failed to list objects: %w", err)
	}

	// copy all objects to the new prefix
	for _, obj := range result.Objects {
		oldKey := obj.Key
		newKey := strings.Replace(oldKey, oldPrefix, newPrefix, 1)

		// use the OSS CopyObject method
		_, err := s.bk.CopyObject(oldKey, newKey)
		if err != nil {
			return fmt.Errorf("failed to copy object %s to %s: %w", oldKey, newKey, err)
		}

		// delete the old object
		if err := s.Delete(context.Background(), oldKey); err != nil {
			return fmt.Errorf("failed to delete old object %s: %w", oldKey, err)
		}
	}

	return nil
}
