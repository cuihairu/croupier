package agent

// Read-only enumeration of crash artifacts (generic capability, cross-platform):
//   Linux  = systemd-coredump directory /var/lib/systemd/coredump (filenames
//   carry exe/pid/uid/signal/epoch)
//   Windows = WER report directories (ReportArchive/ReportQueue/LocalDumps,
//   AppCrash_*.hdmp/.dmp/.wer)
//   macOS  = DiagnosticReports (user + system domains, .ips header-line JSON /
//   .crash text)
// Identity and boundaries (decided on behalf of the user on 2026-10-20, per the
// user's "view only, do not manage" / "generic capability" stance):
//   - Only read directory entries and filename/first-line metadata; do not run
//     diagnostic commands such as coredumpctl/werutil/spindump;
//   - Do not read dump bodies (full core/dmp/ips text contains process memory
//     or sensitive stacks, which is sensitive data);
//   - No privilege escalation: only access paths readable by the agent's
//     ordinary process user; silently skip unreadable directories and never
//     block startup.

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// crashDumpListMax is the per-platform enumeration cap (prevents directory
// bloat from slowing down inspection).
const crashDumpListMax = 20

// CrashDumpEntry is one piece of read-only metadata for a crash artifact.
type CrashDumpEntry struct {
	Platform   string    `json:"platform"`
	Source     string    `json:"source"`
	Name       string    `json:"name"`
	Executable string    `json:"executable,omitempty"`
	Timestamp  time.Time `json:"timestamp"`
	SizeBytes  int64     `json:"sizeBytes"`
}

// crashDumpDirs returns the scan directories per platform (package-level
// variable so tests can inject temporary directories).
var crashDumpDirs = func(goos string) map[string][]string {
	switch goos {
	case "linux":
		return map[string][]string{"systemd-coredump": {"/var/lib/systemd/coredump"}}
	case "windows":
		base := os.Getenv("ProgramData")
		if base == "" {
			base = `C:\ProgramData`
		}
		wer := filepath.Join(base, "Microsoft", "Windows", "WER")
		return map[string][]string{
			"wer-archive": {filepath.Join(wer, "ReportArchive")},
			"wer-queue":   {filepath.Join(wer, "ReportQueue")},
			"wer-local":   {filepath.Join(wer, "LocalDumps")},
		}
	case "darwin":
		home, _ := os.UserHomeDir()
		dirs := map[string][]string{}
		if home != "" {
			dirs["diagnostic-reports-user"] = []string{filepath.Join(home, "Library", "Logs", "DiagnosticReports")}
		}
		dirs["diagnostic-reports-system"] = []string{"/Library/Logs/DiagnosticReports"}
		return dirs
	default:
		return nil
	}
}

// linuxCoreName matches systemd-coredump filenames:
// <exe>-<pid>+<uid>+<sig>+<epoch>.core[.zst|.lz4|.gz]
var linuxCoreName = regexp.MustCompile(`^(.+)-(\d+)\+(\d+)\+(\d+)\+(\d+)\.core(?:\.(?:zst|lz4|gz))?$`)

// darwinIpsHeader is the minimal field surface of the .ips first-line JSON
// (app_name is optional).
var darwinIpsHeader = regexp.MustCompile(`"app_name"\s*:\s*"([^"]+)"`)

// crashDumpExecutableWin matches WER report directory name forms:
// AppCrash_<exe>_... / <exe>_..., taking the first path segment in full as the
// executable name (the whole directory name segment goes into executable).
var crashDumpExecutableWin = regexp.MustCompile(`^([A-Za-z0-9._-]+)`)

// crashDumpPlatform resolves, from the source name, the platform to which the
// artifact convention in the directory belongs. Scan directories are decided
// by runtime.GOOS (which directories the host can see), but the artifact
// convention inside a directory belongs to the source: systemd-coredump is
// linux, diagnostic-reports-* is darwin, wer-* is windows. Separating the two
// means the parser can be verified independently of the host GOOS (just inject
// crashDumpDirs), and cannot misparse when "the host is linux but the directory
// has a WER layout".
func crashDumpPlatform(source string) string {
	switch {
	case strings.HasPrefix(source, "systemd-coredump"):
		return "linux"
	case strings.HasPrefix(source, "diagnostic-reports"):
		return "darwin"
	case strings.HasPrefix(source, "wer-"):
		return "windows"
	default:
		return ""
	}
}

// scanCrashDumps enumerates crash artifacts for the current platform (read-only,
// best-effort, bounded).
func scanCrashDumps() []CrashDumpEntry {
	var out []CrashDumpEntry
	for source, dirs := range crashDumpDirs(runtime.GOOS) {
		goos := crashDumpPlatform(source)
		for _, dir := range dirs {
			out = append(out, scanCrashDumpDir(goos, source, dir)...)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Timestamp.After(out[j].Timestamp) })
	if len(out) > crashDumpListMax {
		out = out[:crashDumpListMax]
	}
	return out
}

// scanCrashDumpDir scans a single directory; a missing/unreadable directory
// always returns nil silently.
func scanCrashDumpDir(goos, source, dir string) []CrashDumpEntry {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []CrashDumpEntry
	for _, e := range entries {
		if e.IsDir() {
			// Windows WER: a report is a directory; take the largest dump/wer
			// file inside it for metadata.
			if goos == "windows" {
				if entry, ok := scanWindowsReportDir(source, dir, e); ok {
					out = append(out, entry)
				}
			}
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		entry := CrashDumpEntry{
			Platform:   goos,
			Source:     source,
			Name:       e.Name(),
			Timestamp:  info.ModTime(),
			SizeBytes:  info.Size(),
			Executable: "",
		}
		switch goos {
		case "linux":
			// Only recognize systemd-coredump filenames
			// (<exe>-<pid>+<uid>+<sig>+<epoch>.core[.zst|...]): README files or
			// manually placed files in the directory are not dumps, and mixing
			// them in would only pollute the crash list.
			m := linuxCoreName.FindStringSubmatch(e.Name())
			if m == nil {
				continue
			}
			entry.Executable = m[1]
			if epoch, err := strconv.ParseInt(m[5], 10, 64); err == nil && epoch > 0 {
				entry.Timestamp = time.Unix(epoch, 0)
			}
		case "darwin":
			if strings.EqualFold(filepath.Ext(e.Name()), ".ips") || strings.EqualFold(filepath.Ext(e.Name()), ".crash") {
				entry.Executable = darwinExecutable(filepath.Join(dir, e.Name()))
			}
		default:
			// Unexpected-platform branches keep the raw metadata (name/size/mtime
			// still have observational value).
		}
		out = append(out, entry)
	}
	return out
}

// windowsReportScanDepth is the maximum drill-down depth of a WER report
// directory tree (ReportQueue/AppCrash_*/<date>/file), bounded to avoid
// infinite descent on malformed directories.
const windowsReportScanDepth = 4

// windowsDumpExt is the set of file extensions treated as dump/report payloads
// in WER report directories.
var windowsDumpExt = map[string]bool{".dmp": true, ".hdmp": true, ".mdmp": true, ".wer": true}

// windowsDump is the largest dump file in a WER report directory tree.
type windowsDump struct {
	rel   string // path relative to the report directory
	size  int64
	mtime time.Time
}

// scanWindowsReportDir extracts metadata for the largest dump file from a WER
// report directory (read-only directory entries). A report is a directory
// tree: ReportArchive|ReportQueue/AppCrash_*/<date>/{*.dmp,*.hdmp,*.wer}; the
// legacy layout with Report.wer directly in the report directory is also
// supported. Skip a report directory if it contains no dump files.
func scanWindowsReportDir(source, parent string, e os.DirEntry) (CrashDumpEntry, bool) {
	dump, ok := largestWindowsDump(filepath.Join(parent, e.Name()), "", 0)
	if !ok {
		return CrashDumpEntry{}, false
	}
	entry := CrashDumpEntry{
		Platform:  "windows",
		Source:    source,
		Name:      filepath.Join(e.Name(), dump.rel),
		Timestamp: dump.mtime,
		SizeBytes: dump.size,
	}
	// The executable name comes from the AppCrash_* report directory holding the
	// dump; in the legacy layout the report directory name is exactly that.
	if seg, _, cut := strings.Cut(dump.rel, string(filepath.Separator)); cut {
		if m := crashDumpExecutableWin.FindStringSubmatch(seg); m != nil {
			entry.Executable = m[1]
		}
	} else if m := crashDumpExecutableWin.FindStringSubmatch(e.Name()); m != nil {
		entry.Executable = m[1]
	}
	return entry, true
}

// largestWindowsDump finds the largest dump file within the drill-down depth
// and returns its path relative to dir.
func largestWindowsDump(dir, rel string, depth int) (windowsDump, bool) {
	if depth > windowsReportScanDepth {
		return windowsDump{}, false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return windowsDump{}, false
	}
	var best windowsDump
	var seen bool
	for _, f := range entries {
		if f.IsDir() {
			if d, ok := largestWindowsDump(filepath.Join(dir, f.Name()), filepath.Join(rel, f.Name()), depth+1); ok {
				if !seen || d.size > best.size {
					best, seen = d, true
				}
			}
			continue
		}
		if !windowsDumpExt[strings.ToLower(filepath.Ext(f.Name()))] {
			continue
		}
		info, err := f.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if !seen || info.Size() > best.size {
			best = windowsDump{rel: filepath.Join(rel, f.Name()), size: info.Size(), mtime: info.ModTime()}
			seen = true
		}
	}
	return best, seen
}

// darwinExecutable reads only the .ips first line (header JSON) to extract
// app_name; for .crash it uses the text "Process:" line. Returns an empty
// string on failure (best-effort, does not read the whole file).
func darwinExecutable(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, 4096)
	n, _ := f.Read(buf)
	head := string(buf[:n])
	if idx := strings.IndexByte(head, '\n'); idx >= 0 {
		head = head[:idx] // .ips: only the first-line JSON matters
	}
	if m := darwinIpsHeader.FindStringSubmatch(head); m != nil {
		return m[1]
	}
	if proc := regexp.MustCompile(`^Process:\s+(\S+)`).FindStringSubmatch(head); proc != nil {
		return proc[1]
	}
	return ""
}
