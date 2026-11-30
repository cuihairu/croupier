package croupier

// F: provider-side file delivery primitive (hotpatch P1 transport slice 1).
//
// Security constraints (all mandatory; any miss rejects):
//   - master switch EnableFileTransfer (off by default)
//   - size cap MaxFileSize (10MB by default)
//   - file name must be a bare basename (path traversal/absolute paths/hidden
//     separators rejected)
//   - sha256 checksum (transfer integrity)
//   - writes only to the staging directory (FileStagingDir), **never applied
//     automatically** — application is orchestrated separately by a later
//     hotpatch runner (backup → replace → self-check → rollback).
//
// wire (protobuf compatible; hand-written codec avoids regenerating every SDK):
//   FilePushRequest  { 1: transferId, 2: fileName, 3: contentSha256(hex), 4: data }
//   FilePushResponse { 1: transferId, 2: ok, 3: storedPath, 4: error }

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// filePushRequest is the hand-written decode result.
type filePushRequest struct {
	transferID    string
	fileName      string
	contentSha256 string
	data          []byte
}

// encodeFilePushRequest hand-writes a protobuf compatible encoding (for tests).
func encodeFilePushRequest(req *filePushRequest) []byte {
	var out []byte
	appendStringField := func(field int, value string) {
		if value == "" {
			return
		}
		out = append(out, byte(field<<3|2))
		out = appendVarint(out, uint64(len(value)))
		out = append(out, value...)
	}
	appendBytesField := func(field int, value []byte) {
		if len(value) == 0 {
			return
		}
		out = append(out, byte(field<<3|2))
		out = appendVarint(out, uint64(len(value)))
		out = append(out, value...)
	}
	appendStringField(1, req.transferID)
	appendStringField(2, req.fileName)
	appendStringField(3, req.contentSha256)
	appendBytesField(4, req.data)
	return out
}

func appendVarint(out []byte, value uint64) []byte {
	for value >= 0x80 {
		out = append(out, byte(value)|0x80)
		value >>= 7
	}
	return append(out, byte(value))
}

// readVarint reads a varint from buf at offset idx, returning (value, new offset).
func readVarint(buf []byte, idx int) (uint64, int, error) {
	var value uint64
	var shift uint
	for {
		if idx >= len(buf) {
			return 0, idx, errors.New("truncated varint")
		}
		b := buf[idx]
		idx++
		value |= uint64(b&0x7F) << shift
		if b < 0x80 {
			return value, idx, nil
		}
		shift += 7
		if shift > 63 {
			return 0, idx, errors.New("varint overflow")
		}
	}
}

// decodeFilePushRequest hand-writes a protobuf compatible decode (unknown fields are skipped).
func decodeFilePushRequest(body []byte) (*filePushRequest, error) {
	req := &filePushRequest{}
	idx := 0
	for idx < len(body) {
		tag, next, err := readVarint(body, idx)
		if err != nil {
			return nil, err
		}
		idx = next
		field := int(tag >> 3)
		wireType := int(tag & 0x7)
		if wireType != 2 { // length-delimited
			return nil, fmt.Errorf("unsupported wire type %d", wireType)
		}
		length, next, err := readVarint(body, idx)
		if err != nil {
			return nil, err
		}
		idx = next
		if idx+int(length) > len(body) {
			return nil, errors.New("truncated field")
		}
		value := body[idx : idx+int(length)]
		idx += int(length)
		switch field {
		case 1:
			req.transferID = string(value)
		case 2:
			req.fileName = string(value)
		case 3:
			req.contentSha256 = string(value)
		case 4:
			req.data = append([]byte(nil), value...)
		}
	}
	return req, nil
}

// safeStagingPath validates that the file name is a bare basename and that the
// resolved path stays inside the staging directory (defends against path
// traversal: ../, absolute paths, separator variants).
func safeStagingPath(stagingDir, fileName string) (string, error) {
	if strings.TrimSpace(fileName) == "" {
		return "", errors.New("file name is required")
	}
	if strings.ContainsAny(fileName, "/\\") || strings.Contains(fileName, "..") ||
		filepath.IsAbs(fileName) || fileName == "." || fileName == ".." {
		return "", fmt.Errorf("file name must be a bare basename: %q", fileName)
	}
	clean := filepath.Clean(filepath.Join(stagingDir, fileName))
	if !strings.HasPrefix(clean, filepath.Clean(stagingDir)+string(os.PathSeparator)) {
		return "", fmt.Errorf("resolved path escapes staging dir: %q", clean)
	}
	return clean, nil
}

// validateFilePush runs all security and integrity checks on an inbound file
// push. Returns the error message (reason included); returns the empty string
// on success.
func (m *TCPManager) validateFilePush(req *filePushRequest) error {
	if !m.config.EnableFileTransfer {
		return errors.New("file transfer is disabled on this provider")
	}
	if strings.TrimSpace(req.transferID) == "" {
		return errors.New("transferId is required")
	}
	if _, err := safeStagingPath(m.fileStagingDir(), req.fileName); err != nil {
		return err
	}
	maxSize := m.config.MaxFileSize
	if maxSize <= 0 {
		maxSize = 10 * 1024 * 1024
	}
	if len(req.data) == 0 {
		return errors.New("file payload is empty")
	}
	if len(req.data) > maxSize {
		return fmt.Errorf("file size %d exceeds max %d", len(req.data), maxSize)
	}
	if strings.TrimSpace(req.contentSha256) == "" {
		return errors.New("contentSha256 is required")
	}
	sum := sha256.Sum256(req.data)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), strings.TrimSpace(req.contentSha256)) {
		return errors.New("checksum mismatch")
	}
	return nil
}

// fileStagingDir returns the staging directory (default ./croupier-staging), making sure it exists.
func (m *TCPManager) fileStagingDir() string {
	dir := strings.TrimSpace(m.config.FileStagingDir)
	if dir == "" {
		dir = "./croupier-staging"
	}
	_ = os.MkdirAll(dir, 0o750)
	return dir
}

// handleFilePushRequest handles the agent → provider file delivery frame:
// after validation passes, the file is written atomically (tmp+rename) into
// the staging directory and a confirmation is returned; failures return an
// error description.
func (m *TCPManager) handleFilePushRequest(body []byte) ([]byte, error) {
	req, err := decodeFilePushRequest(body)
	if err != nil {
		return nil, fmt.Errorf("unmarshal FilePushRequest: %w", err)
	}

	var transferID, storedPath, message string
	ok := false
	if validateErr := m.validateFilePush(req); validateErr != nil {
		message = validateErr.Error()
	} else {
		stagingDir := m.fileStagingDir()
		target, pathErr := safeStagingPath(stagingDir, req.fileName)
		if pathErr != nil {
			message = pathErr.Error()
		} else if writeErr := atomicWriteFile(target, req.data); writeErr != nil {
			message = fmt.Sprintf("write staging file: %v", writeErr)
		} else {
			transferID = req.transferID
			ok = true
			storedPath = target
		}
	}
	return encodeFilePushResponse(filePushResponse{
		transferID: transferID,
		ok:         ok,
		storedPath: storedPath,
		error:      message,
	}), nil
}

// filePushResponse is the hand-written encode result.
type filePushResponse struct {
	transferID string
	ok         bool
	storedPath string
	error      string
}

// encodeFilePushResponse hand-writes a protobuf compatible encoding:
// { 1: transferId(string), 2: ok(bool), 3: storedPath(string), 4: error(string) }.
func encodeFilePushResponse(resp filePushResponse) []byte {
	var out []byte
	if resp.transferID != "" {
		out = append(out, 0x0A)
		out = appendVarint(out, uint64(len(resp.transferID)))
		out = append(out, resp.transferID...)
	}
	if resp.ok {
		out = append(out, 0x10, 0x01)
	}
	if resp.storedPath != "" {
		out = append(out, 0x1A)
		out = appendVarint(out, uint64(len(resp.storedPath)))
		out = append(out, resp.storedPath...)
	}
	if resp.error != "" {
		out = append(out, 0x22)
		out = appendVarint(out, uint64(len(resp.error)))
		out = append(out, resp.error...)
	}
	return out
}

// atomicWriteFile writes a temp file in the same directory first and then
// renames it, so downstream consumers never read a half-written file.
func atomicWriteFile(target string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(target), ".push-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}
