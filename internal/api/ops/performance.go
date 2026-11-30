package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"time"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/common/response"
	"github.com/cuihairu/croupier/internal/platform/settings"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
)

// PerformanceSnapshotResponse is the GET /ops/performance response: effective
// performance settings (L2∧L3 composition + per-key provenance) + Go runtime
// stats + host CPU/memory/disk usage + threshold-overrun annotations.
type PerformanceSnapshotResponse struct {
	Settings settings.PerformanceSettingsSnapshot `json:"settings"`
	Runtime  PerformanceRuntime                   `json:"runtime"`
	Host     PerformanceHost                      `json:"host"`
	// Overload whether current usage crosses the corresponding threshold
	// (threshold 0 = check disabled, always false)
	Overload PerformanceOverload `json:"overload"`
}

// PerformanceRuntime is the Go process runtime stats (OPEN-ISSUES #53).
type PerformanceRuntime struct {
	GoMaxProcs     int     `json:"goMaxProcs"`     // GOMAXPROCS (current scheduler parallelism)
	Goroutines     int     `json:"goroutines"`     // live goroutine count
	HeapAllocBytes uint64  `json:"heapAllocBytes"` // bytes in live heap objects
	HeapSysBytes   uint64  `json:"heapSysBytes"`   // bytes requested from the OS for the heap
	SysBytes       uint64  `json:"sysBytes"`       // total process memory (runtime.MemStats.Sys)
	NumGC          uint32  `json:"numGC"`          // cumulative GC cycles
	GCPauseMs      float64 `json:"gcPauseMs"`      // cumulative GC STW milliseconds
	UptimeSeconds  int64   `json:"uptimeSeconds"`  // process uptime (same as /ops/system/info)
}

// PerformanceHost is host resource usage (gopsutil, outside the process).
type PerformanceHost struct {
	CPUPercent       float64 `json:"cpuPercent"`       // CPU usage % since the last sample
	MemoryUsedPct    float64 `json:"memoryUsedPct"`    // physical memory usage %
	MemoryTotalBytes uint64  `json:"memoryTotalBytes"` // total physical memory
	MemoryUsedBytes  uint64  `json:"memoryUsedBytes"`  // used physical memory
	DiskPath         string  `json:"diskPath"`         // sampled directory (disk holding the process working directory)
	DiskUsedPct      float64 `json:"diskUsedPct"`      // disk usage %
	DiskTotalBytes   uint64  `json:"diskTotalBytes"`
	DiskUsedBytes    uint64  `json:"diskUsedBytes"`
}

// PerformanceOverload threshold-overrun verdict (settings side 0 = no
// filtering, so always false).
type PerformanceOverload struct {
	CPU    bool `json:"cpu"`
	Memory bool `json:"memory"`
	Disk   bool `json:"disk"`
}

// PerformanceGet GET /api/v1/ops/performance — effective performance settings
// + runtime snapshot.
//
// Boundaries (OPEN-ISSUES #53, honest): this endpoint is a **read-side
// snapshot** — the six perf.* keys are not wired to request interception or
// automatic throttling in this batch (overruns are only annotated here and do
// not change request behavior); GOMAXPROCS does not hot-follow
// perf.maxThreadCount (global scheduler changes are risky, to be evaluated
// separately); perf.cacheSize is stored and echoed only in this batch
// (internal/cache has no capacity-limit semantics to hook into yet).
func (h *Handler) PerformanceGet(c *gin.Context) {
	response.Success(c, buildPerformanceSnapshot(h.service.svcCtx))
}

// PerformanceUpdate writes the L3 override and hot-reloads, returning the
// updated snapshot.
func (s *Service) PerformanceUpdate(ctx context.Context, req map[string]jsonNumber, updatedBy string) (PerformanceSnapshotResponse, error) {
	if s == nil || s.svcCtx == nil || s.svcCtx.PlatformSettingModel == nil {
		return PerformanceSnapshotResponse{}, errors.New("settings store unavailable")
	}
	valid := perfWritableKeys()
	for key, num := range req {
		if !valid[key] {
			return PerformanceSnapshotResponse{}, &errorx.CodeError{
				Code:       http.StatusBadRequest,
				Message:    fmt.Sprintf("未知或不可写的性能参数键：%s", key),
				StableCode: "invalid_setting_key",
			}
		}
		if num.Int64() < 0 {
			return PerformanceSnapshotResponse{}, &errorx.CodeError{
				Code:       http.StatusBadRequest,
				Message:    fmt.Sprintf("%s 不能为负数", key),
				StableCode: "validation_failed",
			}
		}
		if perfPctKeys[key] && num.Int64() > 100 {
			return PerformanceSnapshotResponse{}, &errorx.CodeError{
				Code:       http.StatusBadRequest,
				Message:    fmt.Sprintf("%s 为百分比，取值 0-100", key),
				StableCode: "validation_failed",
			}
		}
	}
	store := s.svcCtx.PlatformSettingModel
	for key, num := range req {
		if err := store.Set(ctx, key, num.Raw(), updatedBy); err != nil {
			return PerformanceSnapshotResponse{}, err
		}
	}
	settings.Current().Reload(ctx, store)
	return buildPerformanceSnapshot(s.svcCtx), nil
}

// perfWritableKeys is the performance-settings whitelist (the perf.* subset of
// ValidKeys).
func perfWritableKeys() map[string]bool {
	return map[string]bool{
		settings.KeyPerfMaxCpuPct:      true,
		settings.KeyPerfMaxMemoryPct:   true,
		settings.KeyPerfMaxDiskPct:     true,
		settings.KeyPerfMaxConcurrent:  true,
		settings.KeyPerfMaxThreadCount: true,
		settings.KeyPerfCacheSize:      true,
	}
}

// perfPctKeys are keys with percentage semantics (for the 0-100 validation).
var perfPctKeys = map[string]bool{
	settings.KeyPerfMaxCpuPct:    true,
	settings.KeyPerfMaxMemoryPct: true,
	settings.KeyPerfMaxDiskPct:   true,
}

// PerformancePut PUT /api/v1/ops/performance — writes perf.* L3 overrides key
// by key. Only the six keys are accepted; negatives/percentage overruns get
// 400.
func (h *Handler) PerformancePut(c *gin.Context) {
	var req map[string]jsonNumber
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}
	snap, err := h.service.PerformanceUpdate(c.Request.Context(), req, perfUsername(c))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, snap)
}

// perfStartedAt is the process-start fallback (used when svcCtx.StartTime is
// unreachable; second-level precision is enough for uptime display; when
// reachable, both endpoints share the same source).
var perfStartedAt = time.Now()

// buildPerformanceSnapshot collects runtime + host usage and applies the
// threshold verdicts.
// Collection failures (e.g. host metrics unreadable inside a container)
// degrade to zero values and do not block the snapshot.
func buildPerformanceSnapshot(svcCtx *svc.ServiceContext) PerformanceSnapshotResponse {
	snap := PerformanceSnapshotResponse{
		Settings: settings.Current().PerformanceSettings(),
	}
	// Uptime shares the source with /ops/system/runtime (svcCtx.StartTime);
	// only fall back to the package-level value when missing
	startedAt := perfStartedAt
	if svcCtx != nil && !svcCtx.StartTime.IsZero() {
		startedAt = svcCtx.StartTime
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	snap.Runtime = PerformanceRuntime{
		GoMaxProcs:     runtime.GOMAXPROCS(0),
		Goroutines:     runtime.NumGoroutine(),
		HeapAllocBytes: ms.HeapAlloc,
		HeapSysBytes:   ms.HeapSys,
		SysBytes:       ms.Sys,
		NumGC:          ms.NumGC,
		GCPauseMs:      float64(ms.PauseTotalNs) / 1e6,
		UptimeSeconds:  int64(time.Since(startedAt) / time.Second),
	}

	// CPU: interval 0 = window since the last call, non-blocking
	if pct, err := cpu.Percent(0, false); err == nil && len(pct) > 0 {
		snap.Host.CPUPercent = pct[0]
	}
	if vm, err := mem.VirtualMemory(); err == nil {
		snap.Host.MemoryTotalBytes = vm.Total
		snap.Host.MemoryUsedBytes = vm.Used
		snap.Host.MemoryUsedPct = vm.UsedPercent
	}
	if du, err := disk.Usage("."); err == nil {
		snap.Host.DiskPath = du.Path
		snap.Host.DiskTotalBytes = du.Total
		snap.Host.DiskUsedBytes = du.Used
		snap.Host.DiskUsedPct = du.UsedPercent
	}

	snap.Overload = PerformanceOverload{
		CPU:    snap.Settings.MaxCpuPct > 0 && snap.Host.CPUPercent >= float64(snap.Settings.MaxCpuPct),
		Memory: snap.Settings.MaxMemoryPct > 0 && snap.Host.MemoryUsedPct >= float64(snap.Settings.MaxMemoryPct),
		Disk:   snap.Settings.MaxDiskPct > 0 && snap.Host.DiskUsedPct >= float64(snap.Settings.MaxDiskPct),
	}
	return snap
}

// perfUsername is the audit actor (same convention as
// sitesettings.currentUsername: the gin context's username, defaulting to
// system).
func perfUsername(c *gin.Context) string {
	if v, ok := c.Get("username"); ok {
		if str, ok := v.(string); ok && str != "" {
			return str
		}
	}
	return "system"
}

// jsonNumber accepts any JSON number (int/int64/float) for key-by-key PUT
// body parsing.
type jsonNumber struct {
	raw json.RawMessage
	f   float64
}

func (n jsonNumber) Raw() json.RawMessage { return n.raw }
func (n jsonNumber) Int64() int64         { return int64(n.f) }

func (n *jsonNumber) UnmarshalJSON(data []byte) error {
	n.raw = append(n.raw[:0], data...)
	var f float64
	if err := json.Unmarshal(data, &f); err != nil {
		return err
	}
	n.f = f
	return nil
}
