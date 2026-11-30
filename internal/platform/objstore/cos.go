package objstore

import (
	"context"
	"fmt"
	cos "github.com/tencentyun/cos-go-sdk-v5"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type cosStore struct {
	cli       *cos.Client
	ttl       time.Duration
	sid       string
	sk        string
	publicURL string // public access URL prefix
}

func OpenCOS(_ context.Context, c Config) (Store, error) {
	// build bucket URL
	var bucketURL *url.URL
	if c.Endpoint != "" {
		u, err := url.Parse(c.Endpoint)
		if err != nil {
			return nil, err
		}
		// if host not contains bucket, use path-style
		if !strings.Contains(u.Host, c.Bucket) {
			if !strings.HasSuffix(u.Path, "/"+c.Bucket) {
				u.Path = "/" + c.Bucket
			}
		}
		bucketURL = u
	} else {
		if c.Region == "" {
			return nil, fmt.Errorf("region required for cos when endpoint empty")
		}
		u, _ := url.Parse(fmt.Sprintf("https://%s.cos.%s.myqcloud.com", c.Bucket, c.Region))
		bucketURL = u
	}
	b := &cos.BaseURL{BucketURL: bucketURL}
	cli := cos.NewClient(b, &http.Client{Transport: &cos.AuthorizationTransport{SecretID: c.AccessKey, SecretKey: c.SecretKey}})
	ttl := c.SignedURLTTL
	if ttl == 0 {
		ttl = 15 * time.Minute
	}
	return &cosStore{
		cli:       cli,
		ttl:       ttl,
		sid:       c.AccessKey,
		sk:        c.SecretKey,
		publicURL: c.PublicURL,
	}, nil
}

func (s *cosStore) Put(ctx context.Context, key string, r ReadSeeker, _ int64, contentType string) error {
	key = sanitizeKey(key)

	// If the key contains a path, make sure every parent directory is created
	// so it shows up correctly in List.
	if strings.Contains(key, "/") {
		dir := key[:strings.LastIndex(key, "/")]
		if dir != "" {
			// Create a marker object for each directory level.
			parts := strings.Split(dir, "/")
			for i := range parts {
				prefix := strings.Join(parts[:i+1], "/") + "/"
				// Try to create the directory marker (errors are ignored when it already exists).
				_, _ = s.cli.Object.Put(ctx, prefix, strings.NewReader(""), nil)
			}
		}
	}

	opt := &cos.ObjectPutOptions{}
	if contentType != "" {
		opt.ObjectPutHeaderOptions = &cos.ObjectPutHeaderOptions{ContentType: contentType}
	}
	_, err := s.cli.Object.Put(ctx, key, r, opt)
	return err
}

// Get returns a reader over the object content (COS SDK Object.Get -> resp.Body).
// Returns the SDK error when the object does not exist.
func (s *cosStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	resp, err := s.cli.Object.Get(ctx, sanitizeKey(key), nil)
	if err != nil {
		// Close the body on the failure path too, to avoid leaking connections.
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, err
	}
	return resp.Body, nil
}

func (s *cosStore) SignedURL(ctx context.Context, key string, method string, expiry time.Duration) (string, error) {
	key = sanitizeKey(key)

	// When PublicURL is configured, return the public access URL (unsigned).
	if s.publicURL != "" {
		return strings.TrimRight(s.publicURL, "/") + "/" + key, nil
	}

	// Otherwise return a signed URL.
	if expiry <= 0 {
		expiry = s.ttl
	}
	sec := int64(expiry / time.Second)
	var m string
	switch strings.ToUpper(method) {
	case http.MethodPut:
		m = http.MethodPut
	case http.MethodDelete:
		m = http.MethodDelete
	case http.MethodGet:
		fallthrough
	default:
		m = http.MethodGet
	}
	u, err := s.cli.Object.GetPresignedURL(ctx, m, key, s.sid, s.sk, time.Duration(sec)*time.Second, nil)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

func (s *cosStore) Delete(ctx context.Context, key string) error {
	key = sanitizeDeleteKeyFn(key)

	// For a folder (key ends with /), all objects under it must be removed.
	if strings.HasSuffix(key, "/") {
		// List all objects that start with this prefix.
		resp, _, err := s.cli.Bucket.Get(ctx, &cos.BucketGetOptions{
			Prefix:  key,
			MaxKeys: 1000,
		})
		if err != nil {
			return err
		}

		// Delete every listed object.
		for _, obj := range resp.Contents {
			// Skip the folder marker itself.
			if obj.Key == key {
				continue
			}

			if _, err := s.cli.Object.Delete(ctx, obj.Key); err != nil {
				return err
			}
		}
	}

	// Delete the folder marker itself, or the single file.
	_, err := s.cli.Object.Delete(ctx, key)
	return err
}

func (s *cosStore) List(ctx context.Context, prefix, marker, delimiter string, limit int) (ListResult, error) {
	result := ListResult{
		Objects:  make([]ObjectInfo, 0),
		Prefixes: make([]string, 0),
	}

	// Build the List options.
	opts := &cos.BucketGetOptions{
		Prefix:    prefix,
		Marker:    marker,
		MaxKeys:   limit,
		Delimiter: delimiter,
	}

	// Call COS GetBucket.
	resp, _, err := s.cli.Bucket.Get(ctx, opts)
	if err != nil {
		return ListResult{}, err
	}

	// Handle prefixes (directories).
	result.Prefixes = append(result.Prefixes, resp.CommonPrefixes...)

	// Handle objects.
	for _, obj := range resp.Contents {
		// Parse the timestamp.
		modTime, err := time.Parse(time.RFC3339, obj.LastModified)
		if err != nil {
			continue // skip objects whose timestamp fails to parse
		}

		result.Objects = append(result.Objects, ObjectInfo{
			Key:          obj.Key,
			Size:         int64(obj.Size), // the size COS returns is already int64
			LastModified: modTime,
			ETag:         strings.Trim(obj.ETag, "\""), // the COS ETag is quoted and needs trimming
		})
	}

	// Set pagination info.
	result.IsTruncated = resp.IsTruncated
	result.NextMarker = resp.NextMarker

	return result, nil
}

func (s *cosStore) CreatePrefix(ctx context.Context, prefix string) error {
	prefix = sanitizeKey(prefix)
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	// COS represents a directory as an empty object whose key ends with /.
	_, err := s.cli.Object.Put(ctx, prefix, strings.NewReader(""), nil)
	return err
}

func (s *cosStore) RenamePrefix(_ context.Context, oldPrefix, newPrefix string) error {
	oldPrefix = sanitizeKey(oldPrefix)
	newPrefix = sanitizeKey(newPrefix)

	if !strings.HasSuffix(oldPrefix, "/") {
		oldPrefix += "/"
	}
	if !strings.HasSuffix(newPrefix, "/") {
		newPrefix += "/"
	}

	// List all objects that need renaming.
	result, err := s.List(context.Background(), oldPrefix, "", "", 0)
	if err != nil {
		return fmt.Errorf("failed to list objects: %w", err)
	}

	// Copy all objects to the new prefix.
	ctx := context.Background()
	for _, obj := range result.Objects {
		oldKey := obj.Key
		newKey := strings.Replace(oldKey, oldPrefix, newPrefix, 1)

		// Use the COS Copy method.
		// sourceURL format: <bucket-name>.cos.<region>.myqcloud.com/<object-key>
		_, _, err := s.cli.Object.Copy(ctx, oldKey, newKey, nil)
		if err != nil {
			return fmt.Errorf("failed to copy object %s to %s: %w", oldKey, newKey, err)
		}

		// Delete the old object.
		if err := s.Delete(ctx, oldKey); err != nil {
			return fmt.Errorf("failed to delete old object %s: %w", oldKey, err)
		}
	}

	return nil
}
