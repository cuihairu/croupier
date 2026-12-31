//go:build windows

package agent

import (
	"os"
	"path/filepath"
)

// writeFileNoFollow uses os.Root's handle-relative open. Unlike a lexical
// EvalSymlinks check, Root rejects reparse points (including junctions) that
// escape the configured base between validation and write.
func writeFileNoFollow(base, path string, content []byte, mode os.FileMode) error {
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	rel, err := filepath.Rel(base, path)
	if err != nil {
		return err
	}
	f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(content)
	return err
}
