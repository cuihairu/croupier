package scheduler

import (
	"fmt"
	"strings"
	"time"

	process "github.com/cuihairu/croupier/core/process"
)

// CronSpec is a parsed five-field cron expression.
type CronSpec = process.CronSpec

// ParseCron parses a five-field cron expression (minute hour day month weekday).
// Supports *, numbers, ranges a-b, steps */n and a-b/n, and comma lists.
func ParseCron(expr string) (*CronSpec, error) {
	spec, err := process.ParseCron(expr)
	if err != nil {
		return nil, translateCronError(expr, err)
	}
	return spec, nil
}

func translateCronError(expr string, err error) error {
	if len(expr) == 0 || len(expr) >= 3 && expr[0] == '*' && expr[1] == ' ' && expr[2] == '*' {
		return fmt.Errorf("cron 表达式需要 5 个字段（分 时 日 月 周）: %w", err)
	}
	replacer := strings.NewReplacer(
		"invalid range", "非法区间",
		"invalid value", "非法数值",
		"invalid step", "非法步进",
		"value outside range", "数值超出范围",
	)
	return fmt.Errorf("cron 表达式非法: %s", replacer.Replace(err.Error()))
}

// Slot aligns the trigger time to the minute (idempotency window key).
func Slot(t time.Time) time.Time { return process.Slot(t) }
