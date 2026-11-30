package objstore

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type fileStore struct {
	base         string
	publicPrefix string
	ttl          time.Duration
	publicURL    string // public URL prefix
}

func OpenFile(_ context.Context, c Config) (Store, error) {
	if c.BaseDir == "" {
		return nil, fmt.Errorf("base_dir required for file driver")
	}
	if err := os.MkdirAll(c.BaseDir, 0o755); err != nil {
		return nil, err
	}
	ttl := c.SignedURLTTL
	if ttl == 0 {
		ttl = 15 * time.Minute
	}
	return &fileStore{
		base:         c.BaseDir,
		publicPrefix: "/uploads/",
		ttl:          ttl,
		publicURL:    c.PublicURL,
	}, nil
}

func (s *fileStore) Put(_ context.Context, key string, r ReadSeeker, _ int64, _ string) error {
	key = sanitizeKey(key)
	rawPath := filepath.Join(s.base, filepath.FromSlash(key))

	// Keep the path inside the base directory to prevent path traversal attacks
	safePath, err := s.validateAndCleanPath(rawPath)
	if err != nil {
		return err
	}

	// Ensure the parent directory exists
	if err := os.MkdirAll(filepath.Dir(safePath), 0o755); err != nil {
		return err
	}

	f, err := os.Create(safePath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if _, err := io.Copy(f, r); err != nil {
		return err
	}
	return nil
}

// Get opens the object file and returns a read stream. If the object does not
// exist, it returns an error wrapping os.ErrNotExist.
func (s *fileStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	key = sanitizeKey(key)
	rawPath := filepath.Join(s.base, filepath.FromSlash(key))
	// Keep the path inside the base directory to prevent path traversal attacks
	// (the same gate as Put/Delete)
	safePath, err := s.validateAndCleanPath(rawPath)
	if err != nil {
		return nil, err
	}
	return os.Open(safePath)
}

func (s *fileStore) SignedURL(_ context.Context, key string, method string, _ time.Duration) (string, error) {
	if method == "DELETE" {
		return "", fmt.Errorf("not supported")
	}
	key = sanitizeKey(key)

	// If PublicURL is configured, use it
	if s.publicURL != "" {
		return strings.TrimRight(s.publicURL, "/") + "/" + key, nil
	}

	// Otherwise return a relative path served by the HTTP server's /uploads/ route
	u := url.URL{Path: s.publicPrefix + key}
	return u.String(), nil
}

func (s *fileStore) Delete(_ context.Context, key string) error {
	// sanitizeKey strips trailing slashes, so the directory-key semantics must be
	// captured before sanitizing (see s3Store.Delete).
	isDir := strings.HasSuffix(strings.TrimSpace(key), "/")
	key = sanitizeKey(key)

	// Directory key (trailing slash): delete recursively
	if isDir {
		rawPath := filepath.Join(s.base, filepath.FromSlash(key))
		// Keep the path inside the base directory to prevent path traversal attacks
		safePath, err := s.validateAndCleanPath(rawPath)
		if err != nil {
			return err
		}
		return os.RemoveAll(safePath)
	}

	// Otherwise delete a single file
	rawPath := filepath.Join(s.base, filepath.FromSlash(key))
	// Keep the path inside the base directory to prevent path traversal attacks
	safePath, err := s.validateAndCleanPath(rawPath)
	if err != nil {
		return err
	}
	return os.Remove(safePath)
}

func (s *fileStore) List(_ context.Context, prefix, marker, delimiter string, limit int) (ListResult, error) {
	result := ListResult{
		Objects:  make([]ObjectInfo, 0),
		Prefixes: make([]string, 0),
	}

	// Normalize both values before touching the filesystem. List used to join
	// the raw prefix directly, which let "../" escape the configured base.
	prefix = sanitizeKey(prefix)
	marker = sanitizeKey(marker)
	searchPath, err := s.validateAndCleanPath(filepath.Join(s.base, filepath.FromSlash(prefix)))
	if err != nil {
		return ListResult{}, err
	}

	// Walk the directory
	err = filepath.Walk(searchPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		// Skip the root directory itself
		if path == searchPath {
			return nil
		}

		// Skip files before the marker (used for pagination)
		if marker != "" {
			relPath, _ := filepath.Rel(s.base, path)
			if relPath <= marker {
				return nil
			}
		}

		// Check whether the limit has been reached
		if limit > 0 && len(result.Objects) >= limit {
			result.IsTruncated = true
			if len(result.Objects) > 0 {
				lastObj := result.Objects[len(result.Objects)-1]
				result.NextMarker = lastObj.Key
			}
			return fmt.Errorf("limit reached")
		}

		// With a delimiter in use, a directory becomes a prefix entry
		if info.IsDir() && delimiter != "" {
			relPath, _ := filepath.Rel(s.base, path)
			result.Prefixes = append(result.Prefixes, filepath.ToSlash(relPath)+delimiter)
			return filepath.SkipDir
		}

		// Skip directories
		if info.IsDir() {
			return nil
		}

		// Use the relative path as the key
		relPath, err := filepath.Rel(s.base, path)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(relPath)

		// Append the file info
		result.Objects = append(result.Objects, ObjectInfo{
			Key:          key,
			Size:         info.Size(),
			LastModified: info.ModTime(),
			ETag:         info.ModTime().String(), // no ETag on a filesystem, use the modification time
		})

		return nil
	})

	if err != nil && err.Error() != "limit reached" {
		return ListResult{}, err
	}

	return result, nil
}

func (s *fileStore) CreatePrefix(_ context.Context, prefix string) error {
	prefix = sanitizeKey(prefix)
	// Ensure it ends with /
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	rawPath := filepath.Join(s.base, filepath.FromSlash(prefix))
	// Keep the path inside the base directory to prevent path traversal attacks
	safePath, err := s.validateAndCleanPath(rawPath)
	if err != nil {
		return err
	}
	return os.MkdirAll(safePath, 0o755)
}

func (s *fileStore) RenamePrefix(_ context.Context, oldPrefix, newPrefix string) error {
	oldPrefix = sanitizeKey(oldPrefix)
	newPrefix = sanitizeKey(newPrefix)

	if !strings.HasSuffix(oldPrefix, "/") {
		oldPrefix += "/"
	}
	if !strings.HasSuffix(newPrefix, "/") {
		newPrefix += "/"
	}

	oldRawPath := filepath.Join(s.base, filepath.FromSlash(oldPrefix))
	newRawPath := filepath.Join(s.base, filepath.FromSlash(newPrefix))

	// Keep the path inside the base directory to prevent path traversal attacks
	oldSafePath, err := s.validateAndCleanPath(oldRawPath)
	if err != nil {
		return err
	}
	newSafePath, err := s.validateAndCleanPath(newRawPath)
	if err != nil {
		return err
	}

	return os.Rename(oldSafePath, newSafePath)
}

// validateAndCleanPath ensures the path stays within the base directory and returns the cleaned path.
func (s *fileStore) validateAndCleanPath(path string) (string, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("invalid path: %w", err)
	}
	absBase, err := filepath.Abs(s.base)
	if err != nil {
		return "", fmt.Errorf("invalid base path: %w", err)
	}
	if !strings.HasPrefix(absPath, absBase+string(filepath.Separator)) && absPath != absBase {
		return "", fmt.Errorf("path traversal detected: %s is outside base directory", path)
	}
	return absPath, nil
}

// validatePath ensures the path stays within the base directory to prevent path traversal attacks.
// Deprecated: Use validateAndCleanPath instead for CodeQL compatibility.
func (s *fileStore) validatePath(path string) error {
	_, err := s.validateAndCleanPath(path)
	return err
}
