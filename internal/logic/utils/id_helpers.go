package utils

import (
	"math"
	"strconv"
	"strings"

	"github.com/cuihairu/croupier/internal/common/errorx"
)

// ParseUintID parses string ID to uint with label.
func ParseUintID(id, label string) (uint, error) {
	if strings.TrimSpace(id) == "" {
		return 0, errorx.NewBadRequest(label + "不能为空")
	}
	// Parse with the width of the target type uint itself (strconv.IntSize): ParseUint's
	// success upper bound is exactly the uint upper bound, so uint(value) is provably safe on any
	// platform (acknowledged by CodeQL go/incorrect-integer-conversion); no always-false-on-64-bit dead branch guard is needed.
	value, err := strconv.ParseUint(id, 10, strconv.IntSize)
	if err != nil {
		return 0, errorx.NewBadRequest(label + "无效")
	}
	if value == 0 {
		return 0, errorx.NewBadRequest(label + "必须大于0")
	}
	// Platform IDs are echoed back as int64 in the API contract (DTO Id field convention), so
	// inputs beyond MaxInt64 are not representable and are rejected outright; this reachable (testable)
	// branch also makes the downstream int64(parsed result) conversion provably safe (CodeQL UpperBoundCheckGuard narrowed bit width).
	if value > math.MaxInt64 {
		return 0, errorx.NewBadRequest(label + "超出有效范围")
	}
	return uint(value), nil
}
