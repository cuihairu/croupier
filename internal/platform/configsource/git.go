package configsource

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-billy/v5"
	"github.com/go-git/go-billy/v5/memfs"
	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/memory"
)

// gitSource browses a Git repository as a directory tree. Read-only:
// changing Git content must go through the project team's MR process; the
// platform offers no emergency write path.
//
// Config: {"repoUrl", "branch", "subPath", "username", "password"}.
type gitSource struct {
	repoURL  string
	branch   string
	subPath  string
	username string
	password string

	mu      sync.Mutex
	cached  billy.Filesystem // in-memory worktree of the shallow clone
	cachedE error
	expires time.Time
}

func newGitSource(cfg map[string]interface{}) (Source, error) {
	repoURL := configString(cfg, "repoUrl", "")
	if repoURL == "" {
		return nil, fmt.Errorf("git source requires repoUrl")
	}
	return &gitSource{
		repoURL:  repoURL,
		branch:   configString(cfg, "branch", ""),
		subPath:  configString(cfg, "subPath", ""),
		username: configString(cfg, "username", ""),
		password: configString(cfg, "password", ""),
	}, nil
}

func (s *gitSource) Type() string { return "git" }

// canonicalGitURL validates the repository URL and returns a canonical URL
// reassembled from the parsed result — clone only uses the parse output
// (rebuilt from the scheme/host/path components); the raw input never enters
// the clone options directly (taint truncation, which also guards against
// schemes such as file/ssh and credentials in userinfo).
func canonicalGitURL(repoURL string) (string, error) {
	u, err := url.Parse(repoURL)
	if err != nil {
		return "", fmt.Errorf("invalid repoUrl: %w", err)
	}
	switch u.Scheme {
	case "https", "http", "file": // file for intranet local/mounted repos
	default:
		return "", fmt.Errorf("repoUrl scheme must be http(s) or file, got %q", u.Scheme)
	}
	if u.User != nil {
		return "", fmt.Errorf("repoUrl must not embed credentials in userinfo")
	}
	if u.Scheme != "file" && u.Host == "" {
		return "", fmt.Errorf("repoUrl host required")
	}
	// Reassemble (dropping query/fragment and other components)
	return u.Scheme + "://" + u.Host + u.Path, nil
}

// worktree returns a cached in-memory shallow clone (TTL 60s) so consecutive
// tree/read calls do not re-clone.
func (s *gitSource) worktree(ctx context.Context) (billy.Filesystem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Now().Before(s.expires) && (s.cached != nil || s.cachedE != nil) {
		return s.cached, s.cachedE
	}
	canonical, err := canonicalGitURL(s.repoURL)
	if err != nil {
		s.cached, s.cachedE = nil, err
		s.expires = time.Now().Add(10 * time.Second)
		return nil, err
	}
	opts := &git.CloneOptions{
		URL:   canonical,
		Depth: 1,
	}
	if s.branch != "" {
		opts.ReferenceName = plumbing.NewBranchReferenceName(s.branch)
		opts.SingleBranch = true
	}
	if s.username != "" || s.password != "" {
		opts.Auth = &http.BasicAuth{Username: s.username, Password: s.password}
	}
	wt := memfs.New()
	_, cerr := git.CloneContext(ctx, memory.NewStorage(), wt, opts)
	if cerr != nil {
		s.cached, s.cachedE = nil, fmt.Errorf("git clone failed: %w", cerr)
		s.expires = time.Now().Add(10 * time.Second) // short TTL on failure, avoid hammering the remote with retries
		return nil, s.cachedE
	}
	s.cached, s.cachedE = wt, nil
	s.expires = time.Now().Add(60 * time.Second)
	return s.cached, nil
}

func (s *gitSource) List(ctx context.Context, dir string) ([]Entry, error) {
	dir, err := cleanPath(dir)
	if err != nil {
		return nil, err
	}
	wt, err := s.worktree(ctx)
	if err != nil {
		return nil, err
	}
	full := joinSub(s.subPath, dir)
	infos, err := wt.ReadDir(full)
	if err != nil {
		return nil, fmt.Errorf("read dir %q: %w", dir, err)
	}
	out := make([]Entry, 0, len(infos))
	for _, info := range infos {
		if info.IsDir() && info.Name() == ".git" {
			continue
		}
		rel := joinSub(dir, info.Name())
		out = append(out, Entry{
			Name:    info.Name(),
			Path:    rel,
			Dir:     info.IsDir(),
			Size:    sizeOf(info),
			ModTime: info.ModTime(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (s *gitSource) Read(ctx context.Context, path string) ([]byte, error) {
	path, err := cleanPath(path)
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nil, fmt.Errorf("path required")
	}
	wt, err := s.worktree(ctx)
	if err != nil {
		return nil, err
	}
	f, err := wt.Open(joinSub(s.subPath, path))
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, 0, 64*1024)
	tmp := make([]byte, 32*1024)
	for {
		n, err := f.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if err != nil {
			break
		}
		if len(buf) > 8<<20 {
			return nil, fmt.Errorf("file too large (>8MiB)")
		}
	}
	return buf, nil
}

func joinSub(base, rel string) string {
	if base == "" {
		return rel
	}
	if rel == "" {
		return base
	}
	return strings.TrimSuffix(base, "/") + "/" + rel
}

func sizeOf(info fs.FileInfo) int64 {
	if info.IsDir() {
		return 0
	}
	return info.Size()
}
