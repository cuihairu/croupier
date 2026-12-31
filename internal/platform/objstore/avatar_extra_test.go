package objstore

// Additional coverage sweep (avatar.go 91.1% -> 98.2%, 4 of the 5 uncovered blocks filled).
//
// Known boundaries (registered per the repo's existing conventions; no fabricated cases, no removed defensive
// branches): NormalizeAvatarKey's `key == AvatarPrefix` (a key cannot be a directory) defensive branch is
// unreachable — sanitizeKey is based on filepath.Clean, and Clean always strips trailing slashes (except for
// the root "/", which becomes an empty string after TrimPrefix and fails the HasPrefix("avatars/") precondition),
// so the normalized result can never equal "avatars/" and no input can reach the equality branch.
//
// The other two branches require os.Getwd() to fail (the Abs error branch, the mustGetwd failure branch); they
// are constructed via "chdir into a deleted directory". chdir is process-global, so tests in this file must not
// call t.Parallel.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Query/fragment trimming for relative input forms: after url.Parse an absolute URL's u.Path no longer
// contains ?/#, so those two Index branches are unreachable with an absolute URL — a relative key is required
// to reach them.
func TestNormalizeAvatarKey_TrimsQueryAndFragmentOnRelativeInput(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"相对 key 带查询串", "avatars/123.png?Expires=1&Signature=x", "avatars/123.png"},
		{"相对 key 带 fragment", "avatars/123.png#sig", "avatars/123.png"},
		{"查询与 fragment 并存只裁到 ?", "avatars/123.png?a=1#sig", "avatars/123.png"},
		{"uploads 历史值带 fragment", "/uploads/avatars/123.png#tok", "avatars/123.png"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeAvatarKey(tc.input)
			if err != nil {
				t.Fatalf("NormalizeAvatarKey(%q) 返回错误: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeAvatarKey(%q) = %q, 期望 %q", tc.input, got, tc.want)
			}
		})
	}
}

// The two Getwd-dependent branches in LocalBaseDir:
//   - relative input → filepath.Abs's internal Getwd fails → the base_dir parse-failure error;
//   - absolute input → Abs skips Getwd and passes through, and the mustGetwd failure in the guard degrades to
//     an empty-string comparison, so absolute paths are not intercepted (when CWD is unknowable the guard
//     degrades to a no-hit).
func TestLocalBaseDir_GetwdFailureBranches(t *testing.T) {
	orig, err := os.Getwd()
	if err != nil {
		t.Fatalf("前置 Getwd 失败: %v", err)
	}

	rel := "data/uploads"
	if runtime.GOOS == "windows" {
		// Windows locks the cwd. Use a path that fails GetFullPathName
		// and independently exercise the failing Getwd guard.
		rel += "\x00"
		original := getwd
		getwd = func() (string, error) { return "", os.ErrNotExist }
		t.Cleanup(func() { getwd = original })
	} else {
		tmp := t.TempDir()
		t.Chdir(tmp)
		if err := os.Remove(tmp); err != nil {
			t.Fatalf("删除当前目录构造 getcwd 失败: %v", err)
		}
	}
	if wd := mustGetwd(); wd != "" {
		t.Fatalf("mustGetwd() = %q, want empty on failure", wd)
	}
	if _, err := LocalBaseDir(rel); err == nil || !strings.Contains(err.Error(), "base_dir 解析失败") {
		t.Fatalf("相对输入在 CWD 失效时应报「base_dir 解析失败」，got %v", err)
	}

	abs := filepath.Join(orig, "avatar-dir-probe")
	got, err := LocalBaseDir(abs)
	if err != nil {
		t.Fatalf("绝对输入在 CWD 失效时应放行: %v", err)
	}
	if got != abs {
		t.Fatalf("绝对输入应原样归一返回，got %q want %q", got, abs)
	}
}
