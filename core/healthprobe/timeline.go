package healthprobe

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// TimelineWriter is the local retention of the failure-window timeline (source-of-truth channel; no loss while offline).
type TimelineWriter interface {
	AppendWindow(ev WindowEvent) error
}

// FileTimeline is a JSON-lines append file (one window event per line).
type FileTimeline struct {
	mu sync.Mutex
	f  *os.File
}

// OpenFileTimeline opens (creating parent dirs when needed) the local timeline file.
func OpenFileTimeline(path string) (*FileTimeline, error) {
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create timeline dir: %w", err)
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open timeline file: %w", err)
	}
	return &FileTimeline{f: f}, nil
}

// AppendWindow appends one window event (a JSON line).
func (t *FileTimeline) AppendWindow(ev WindowEvent) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.f == nil {
		return fmt.Errorf("timeline closed")
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	if _, err := t.f.Write(append(line, '\n')); err != nil {
		return err
	}
	return t.f.Sync()
}

// Close flushes to disk and closes the file.
func (t *FileTimeline) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.f == nil {
		return nil
	}
	err := t.f.Close()
	t.f = nil
	return err
}

// LoadTimeline reads back all window events (in file order).
func LoadTimeline(path string) ([]WindowEvent, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []WindowEvent
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var ev WindowEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			return out, fmt.Errorf("decode timeline line: %w", err)
		}
		out = append(out, ev)
	}
	return out, sc.Err()
}
