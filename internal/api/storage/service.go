package storage

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/logic/utils"
	objstore "github.com/cuihairu/croupier/internal/platform/objstore"
	"github.com/cuihairu/croupier/internal/svc"
)

type Service struct {
	svcCtx *svc.ServiceContext
}

func NewService(svcCtx *svc.ServiceContext) *Service {
	return &Service{svcCtx: svcCtx}
}

func (s *Service) requireStore() (objstore.Store, error) {
	if s == nil || s.svcCtx == nil || s.svcCtx.ObjectStore == nil {
		return nil, errorx.NewBadRequest("对象存储未配置")
	}
	return s.svcCtx.ObjectStore, nil
}

// Permission ID for the generic object interface (AUD-016): see uploads:write
// (file upload) in configs/permissions.json for the catalog; superadmins pass
// through via HasAdminRole without a specific permission row. This permission
// guards both write operations (upload/overwrite/delete/directory changes)
// and ordinary signed access — signed links hand out temporary download
// capability for the object, the same operation domain.
const storagePermission = "uploads:write"

// requirePermission is the service-layer permission gate (AUD-016, same
// pattern as the backup domain): being logged in is not itself an operation
// grant — previously authentication alone could touch shared backup/release
// objects.
func (s *Service) requirePermission(ctx context.Context, message string, required ...string) error {
	if s == nil || s.svcCtx == nil {
		return errorx.NewInternalError("对象存储服务未初始化")
	}
	_, _, err := utils.RequireAnyPermission(ctx, s.svcCtx, message, required...)
	return err
}

// auditStorage is the unified trail for sensitive object-storage write paths
// (AUD-049): denied (rejected by the permission gate) and success (after the
// side effect completes) share one event type, differing only in outcome.
// actor is the request-context username (left empty without a context; the
// record can still be traced by event type + path).
func (s *Service) auditStorage(ctx context.Context, event audit.AuditEventType, state, operation, path string, extra map[string]interface{}) {
	details := map[string]interface{}{"operation": operation}
	for k, v := range extra {
		details[k] = v
	}
	actor := ""
	if name, err := utils.CurrentUsername(ctx); err == nil {
		actor = name
	}
	audit.LogWrite(s.svcCtx.AuditService, ctx, event, state, actor, "storage_object", path, details)
}

// requireStoragePermission denies operations on the generic object store
// (AUD-016).
func (s *Service) requireStoragePermission(ctx context.Context) error {
	return s.requirePermission(ctx, "无权操作对象存储", "admin:all", storagePermission)
}

// requireSignedPermission decides the permission required for signed access by
// path domain (AUD-016): read capability under protected prefixes mirrors the
// owning subsystem's existing authorization (backups/ → backup:read, aligned
// with backup download; releases/ → superadmin only), while other paths use
// the storage-domain permission. Otherwise an operator holding only
// uploads:write could mint download links for backup objects, bypassing the
// backup download authorization.
func (s *Service) requireSignedPermission(ctx context.Context, p string) error {
	if kind, ok := protectedPrefixKind(p); ok {
		switch kind {
		case "backups":
			return s.requirePermission(ctx, "无权下载备份对象", "admin:all", "backup:read")
		case "releases":
			return s.requirePermission(ctx, "无权访问发布产物", "admin:all")
		}
	}
	return s.requireStoragePermission(ctx)
}

// Protected prefixes (AUD-016): objects under these prefixes are written by
// platform services (backup executor, release upload, archive export); the
// generic object interface must not overwrite, delete, or change directories
// there, so low-privilege accounts or mistakes cannot break the platform's
// recovery/release capability. Reads (list / signed download) are not covered
// by this restriction and are gated by read permissions instead.
var protectedStoragePrefixes = []string{
	"backups/",
	"releases/",
	"archives/",
	"exports/",
}

// protectedPrefixKind returns the protected prefix a path hits (matched on
// directory boundaries) plus the object category that prefix represents. Rule:
// the path being exactly the prefix's directory or living under it (including
// wildcard or trailing-slash spellings) counts as a hit; only literal prefix
// equality is used.
func protectedPrefixKind(path string) (string, bool) {
	for _, prefix := range protectedStoragePrefixes {
		// Match both the bare directory name ("backups") and the directory
		// prefix ("backups/", "backups/x") spellings: the directory-marker object
		// and objects under the directory both belong to the platform's reserved
		// namespace.
		trimmed := strings.TrimSuffix(prefix, "/")
		if path == trimmed || strings.HasPrefix(path, prefix) {
			return trimmed, true
		}
	}
	return "", false
}

// guardWritablePath rejects any write operation targeting a protected prefix
// (AUD-016). Callers pass an already-normalized path; empty paths are caught
// first by each operation's own required-field validation.
func guardWritablePath(path string) error {
	if path == "" {
		return nil
	}
	if kind, ok := protectedPrefixKind(path); ok {
		return errorx.NewForbiddenWithCode("retention_prefix_forbidden",
			fmt.Sprintf("%s 对象由平台维护，通用对象接口不允许写入或变更", kind), nil)
	}
	return nil
}

// joinStoragePath is a test seam over path.Join: with an empty argument slice
// Join returns "", so the clean == "." fallback branch in normalizeStoragePath
// is unreachable in real calls; only tests can inject an always-"."
// implementation to exercise it.
var joinStoragePath = path.Join

// normalizeStoragePath is the test seam for the path normalization function
// (var form for easy injection): the default implementation always keeps the
// trailing slash for non-empty results, so the "re-append the trailing slash"
// defensive branches in ListObjects/DeleteObject/BatchDeleteObjects are
// unreachable in real calls; only tests can inject a de-slashing
// implementation to exercise them.
var normalizeStoragePath = func(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.ReplaceAll(raw, "\\", "/")
	hadTrailingSlash := strings.HasSuffix(raw, "/")
	raw = strings.TrimLeft(raw, "/")

	parts := strings.Split(raw, "/")
	cleanParts := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			continue
		}
		cleanParts = append(cleanParts, part)
	}
	clean := joinStoragePath(cleanParts...)
	if clean == "." {
		clean = ""
	}
	if clean != "" && hadTrailingSlash {
		clean += "/"
	}
	return clean
}

// SignedUrl generates a signed URL for object access
func (s *Service) SignedUrl(ctx context.Context, req *SignedUrlRequest) (*SignedUrlResponse, error) {
	store, err := s.requireStore()
	if err != nil {
		return nil, err
	}
	path := normalizeStoragePath(req.Path)
	if path == "" {
		return nil, errorx.NewBadRequest("path is required")
	}
	if err := s.requireSignedPermission(ctx, path); err != nil {
		return nil, err
	}
	expiry := time.Duration(req.Expire) * time.Second
	url, err := store.SignedURL(ctx, path, "GET", expiry)
	if err != nil {
		return nil, errorx.NewInternalError(fmt.Sprintf("获取签名链接失败: %v", err))
	}
	return &SignedUrlResponse{URL: url}, nil
}

// ListObjects lists objects in the storage
func (s *Service) ListObjects(ctx context.Context, req *ListObjectsRequest) (*ListObjectsResponse, error) {
	store, err := s.requireStore()
	if err != nil {
		return nil, err
	}
	// AUD-039: the list read surface belongs to the storage management surface
	// and uses the same coarse-grained gate (admin:all | uploads:write, the
	// same permission as the AUD-016 write surface); prefix-level ABAC comes
	// later.
	if err := s.requireStoragePermission(ctx); err != nil {
		return nil, err
	}
	prefix := normalizeStoragePath(req.Prefix)
	if prefix != "" && strings.HasSuffix(req.Prefix, "/") && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	limit := req.MaxKeys
	if limit <= 0 {
		limit = req.Limit
	}
	result, err := store.List(ctx, prefix, normalizeStoragePath(req.Marker), req.Delimiter, limit)
	if err != nil {
		return nil, errorx.NewInternalError(fmt.Sprintf("获取对象列表失败: %v", err))
	}

	objects := make([]ObjectInfo, 0, len(result.Objects))
	for _, obj := range result.Objects {
		objects = append(objects, ObjectInfo{
			Key:          obj.Key,
			Size:         obj.Size,
			LastModified: obj.LastModified.Format(time.RFC3339),
			ETag:         obj.ETag,
			StorageClass: obj.StorageClass,
		})
	}

	return &ListObjectsResponse{
		Objects:     objects,
		Prefixes:    result.Prefixes,
		IsTruncated: result.IsTruncated,
		NextMarker:  result.NextMarker,
	}, nil
}

// UploadObject uploads an object to storage
func (s *Service) UploadObject(ctx context.Context, req *UploadObjectRequest) (*UploadObjectResponse, error) {
	store, err := s.requireStore()
	if err != nil {
		return nil, err
	}

	path := normalizeStoragePath(req.Path)
	if path == "" {
		path = normalizeStoragePath(req.PreassignedID)
	}
	if path == "" {
		path = normalizeStoragePath(req.OriginalName)
	}
	if path == "" {
		return nil, errorx.NewBadRequest("path is required")
	}
	if err := s.requireStoragePermission(ctx); err != nil {
		s.auditStorage(ctx, audit.EventStorageUpload, audit.StateDenied, "upload", path, nil)
		return nil, err
	}
	if err := guardWritablePath(path); err != nil {
		return nil, err
	}

	reader := req.File
	size := req.Size
	contentType := strings.TrimSpace(req.ContentType)
	if reader == nil {
		if strings.TrimSpace(req.Content) == "" {
			return nil, errorx.NewBadRequest("file is required")
		}
		payload := strings.NewReader(req.Content)
		reader = payload
		size = int64(payload.Len())
		if contentType == "" {
			contentType = "text/plain; charset=utf-8"
		}
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	if _, err := reader.Seek(0, io.SeekStart); err != nil {
		return nil, errorx.NewInternalError(fmt.Sprintf("重置上传流失败: %v", err))
	}
	if err := store.Put(ctx, path, reader, size, contentType); err != nil {
		return nil, errorx.NewInternalError(fmt.Sprintf("上传对象失败: %v", err))
	}
	s.auditStorage(ctx, audit.EventStorageUpload, audit.StateSuccess, "upload", path, nil)
	return &UploadObjectResponse{Path: path}, nil
}

// DeleteObject deletes an object from storage
func (s *Service) DeleteObject(ctx context.Context, req *DeleteObjectRequest) (*DeleteObjectResponse, error) {
	store, err := s.requireStore()
	if err != nil {
		return nil, err
	}
	path := normalizeStoragePath(req.Path)
	if path == "" {
		return nil, errorx.NewBadRequest("path is required")
	}
	if err := s.requireStoragePermission(ctx); err != nil {
		s.auditStorage(ctx, audit.EventStorageDelete, audit.StateDenied, "delete", path, nil)
		return nil, err
	}
	if err := guardWritablePath(path); err != nil {
		return nil, err
	}
	if strings.HasSuffix(req.Path, "/") && !strings.HasSuffix(path, "/") {
		path += "/"
	}
	if err := store.Delete(ctx, path); err != nil {
		return nil, errorx.NewInternalError(fmt.Sprintf("删除对象失败: %v", err))
	}
	s.auditStorage(ctx, audit.EventStorageDelete, audit.StateSuccess, "delete", path, nil)
	return &DeleteObjectResponse{Path: path}, nil
}

// BatchDeleteObjects batch deletes objects from storage
func (s *Service) BatchDeleteObjects(ctx context.Context, req *BatchDeleteObjectsRequest) (*BatchDeleteObjectsResponse, error) {
	store, err := s.requireStore()
	if err != nil {
		return nil, err
	}
	if len(req.Paths) == 0 {
		return nil, errorx.NewBadRequest("paths is required")
	}
	if err := s.requireStoragePermission(ctx); err != nil {
		s.auditStorage(ctx, audit.EventStorageDelete, audit.StateDenied, "batch_delete", "", nil)
		return nil, err
	}
	// Reject the whole batch on a protected prefix rather than skipping
	// individual entries: avoid the partial-execution state of "the rest
	// deleted but protected entries failed", so callers can split and retry.
	for _, rawPath := range req.Paths {
		if err := guardWritablePath(normalizeStoragePath(rawPath)); err != nil {
			return nil, err
		}
	}

	resp := &BatchDeleteObjectsResponse{
		Deleted: make([]string, 0, len(req.Paths)),
		Failed:  make([]string, 0),
	}
	for _, rawPath := range req.Paths {
		path := normalizeStoragePath(rawPath)
		if path == "" {
			continue
		}
		if strings.HasSuffix(rawPath, "/") && !strings.HasSuffix(path, "/") {
			path += "/"
		}
		if err := store.Delete(ctx, path); err != nil {
			slog.ErrorContext(ctx, "批量删除对象失败", "path", path, "error", err)
			resp.Failed = append(resp.Failed, path)
			continue
		}
		resp.Deleted = append(resp.Deleted, path)
	}
	// AUD-049: the per-item success/failure counts of a batch delete are logged
	// too (failed items are in the individual store.Delete logs).
	s.auditStorage(ctx, audit.EventStorageDelete, audit.StateSuccess, "batch_delete", "",
		map[string]interface{}{"deleted": len(resp.Deleted), "failed": len(resp.Failed)})
	return resp, nil
}

// CreateDirectory creates a directory in storage
func (s *Service) CreateDirectory(ctx context.Context, req *CreateDirectoryRequest) (*CreateDirectoryResponse, error) {
	store, err := s.requireStore()
	if err != nil {
		return nil, err
	}

	prefix := normalizeStoragePath(req.Prefix)
	if prefix == "" {
		return nil, errorx.NewBadRequest("prefix is required")
	}
	if err := s.requireStoragePermission(ctx); err != nil {
		s.auditStorage(ctx, audit.EventStorageDirectory, audit.StateDenied, "directory_create", prefix, nil)
		return nil, err
	}
	if err := guardWritablePath(prefix); err != nil {
		return nil, err
	}
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}

	if err := store.CreatePrefix(ctx, prefix); err != nil {
		slog.ErrorContext(ctx, "创建目录失败", "prefix", prefix, "error", err)
		return nil, errorx.NewInternalError(fmt.Sprintf("创建目录失败: %v", err))
	}

	slog.InfoContext(ctx, "创建目录成功", "prefix", prefix)
	s.auditStorage(ctx, audit.EventStorageDirectory, audit.StateSuccess, "directory_create", prefix, nil)
	return &CreateDirectoryResponse{Prefix: prefix}, nil
}

// RenameDirectory renames a directory in storage
func (s *Service) RenameDirectory(ctx context.Context, req *RenameDirectoryRequest) (*RenameDirectoryResponse, error) {
	store, err := s.requireStore()
	if err != nil {
		return nil, err
	}
	oldPrefix := normalizeStoragePath(req.OldPrefix)
	newPrefix := normalizeStoragePath(req.NewPrefix)
	if oldPrefix == "" || newPrefix == "" {
		return nil, errorx.NewBadRequest("oldPrefix and newPrefix are required")
	}
	if err := s.requireStoragePermission(ctx); err != nil {
		s.auditStorage(ctx, audit.EventStorageDirectory, audit.StateDenied, "directory_rename", oldPrefix, nil)
		return nil, err
	}
	// Rename checks both directions: moving out of a protected prefix equally
	// reshapes the platform's namespace layout.
	if err := guardWritablePath(oldPrefix); err != nil {
		return nil, err
	}
	if err := guardWritablePath(newPrefix); err != nil {
		return nil, err
	}
	if !strings.HasSuffix(oldPrefix, "/") {
		oldPrefix += "/"
	}
	if !strings.HasSuffix(newPrefix, "/") {
		newPrefix += "/"
	}
	if err := store.RenamePrefix(ctx, oldPrefix, newPrefix); err != nil {
		return nil, errorx.NewInternalError(fmt.Sprintf("重命名目录失败: %v", err))
	}
	s.auditStorage(ctx, audit.EventStorageDirectory, audit.StateSuccess, "directory_rename", oldPrefix, nil)
	return &RenameDirectoryResponse{
		OldPrefix: oldPrefix,
		NewPrefix: newPrefix,
	}, nil
}
