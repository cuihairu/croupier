package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/cuihairu/croupier/internal/platform/approvals"
	"github.com/google/uuid"
)

// errUsage means the usage has been printed (stdout); main only needs to
// exit with code 1 and must not print the error again.
var errUsage = errors.New("usage printed")

func main() {
	if err := run(os.Args); err != nil {
		if !errors.Is(err, errUsage) {
			log.Print(err)
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	// check the command-line arguments
	prog := ""
	if len(args) > 0 {
		prog = args[0]
	}
	if len(args) < 2 {
		printUsage(prog)
		return errUsage
	}

	storeType := args[1]
	var dsn string
	if len(args) > 2 {
		dsn = args[2]
	}

	// create the store
	var store approvals.Store
	var err error

	switch storeType {
	case "mem":
		store = approvals.NewMemStore()
		fmt.Println("使用内存存储")
	case "sqlite":
		if dsn == "" {
			// create the data directory
			_ = os.MkdirAll("data", 0755)
			dsn = filepath.Join("data", "approvals.db")
		}
		store, err = approvals.NewSQLiteStore(dsn)
		if err != nil {
			return fmt.Errorf("创建 SQLite 存储失败: %v", err)
		}
		fmt.Printf("使用 SQLite 存储: %s\n", dsn)
	case "pg":
		if dsn == "" {
			return errors.New("PostgreSQL 需要提供 DSN")
		}
		store, err = approvals.NewPGStore(dsn)
		if err != nil {
			return fmt.Errorf("创建 PostgreSQL 存储失败: %v", err)
		}
		fmt.Printf("使用 PostgreSQL 存储: %s\n", dsn)
	default:
		return fmt.Errorf("不支持的存储类型: %s", storeType)
	}

	// demonstrate store operations
	return demonstrateStore(store)
}

func printUsage(prog string) {
	fmt.Printf("用法: %s <存储类型> [DSN]\n", prog)
	fmt.Println("存储类型:")
	fmt.Println("  mem     - 内存存储（默认）")
	fmt.Println("  sqlite  - SQLite 存储")
	fmt.Println("  pg      - PostgreSQL 存储")
	fmt.Println("\n示例:")
	fmt.Printf("  %s mem\n", prog)
	fmt.Printf("  %s sqlite data/approvals.db\n", prog)
	fmt.Printf("  %s pg postgres://user:pass@localhost:5432/db?sslmode=disable\n", prog)
}

func demonstrateStore(store approvals.Store) error {
	fmt.Println("\n=== 演示 Approvals 存储操作 ===")

	// 1. create a pending approval request
	approval := &approvals.Approval{
		ID:             uuid.New().String(),
		State:          "pending",
		FunctionID:     "player.ban",
		GameID:         "game-001",
		Env:            "production",
		Actor:          "admin-001",
		Mode:           "invoke",
		IdempotencyKey: uuid.New().String(),
		Route:          "/api/v1/functions/player.ban",
		Payload:        []byte(`{"playerId": "player123", "reason": "违规操作", "duration": 3600}`),
	}

	fmt.Printf("\n1. 创建审批请求: %s\n", approval.ID)
	created, err := store.Create(approval)
	if err != nil {
		return fmt.Errorf("创建失败: %v", err)
	}
	fmt.Printf("   状态: %s\n", created.State)
	fmt.Printf("   功能: %s\n", created.FunctionID)

	// 2. fetch the approval request
	fmt.Printf("\n2. 获取审批请求\n")
	retrieved, err := store.Get(approval.ID)
	if err != nil {
		return fmt.Errorf("获取失败: %v", err)
	}
	fmt.Printf("   创建时间: %s\n", retrieved.CreatedAt.Format("2006-01-02 15:04:05"))

	// 3. list all pending approval requests
	fmt.Printf("\n3. 列出所有待审批请求\n")
	pending, total, err := store.List(
		approvals.Filter{State: "pending"},
		approvals.Page{Page: 1, Size: 10},
	)
	if err != nil {
		return fmt.Errorf("列表查询失败: %v", err)
	}
	fmt.Printf("   总数: %d\n", total)
	fmt.Printf("   当前页: %d\n", len(pending))

	// 4. create more test data
	fmt.Printf("\n4. 创建更多测试数据\n")
	testApprovals := []*approvals.Approval{
		{
			ID:         uuid.New().String(),
			State:      "pending",
			FunctionID: "player.unban",
			GameID:     "game-001",
			Env:        "production",
			Actor:      "admin-002",
			Payload:    []byte(`{"playerId": "player456"}`),
		},
		{
			ID:         uuid.New().String(),
			State:      "approved",
			FunctionID: "config.update",
			GameID:     "game-002",
			Env:        "staging",
			Actor:      "admin-001",
			Reason:     "配置更新已批准",
			Payload:    []byte(`{"key": "maxPlayers", "value": 1000}`),
		},
	}

	for _, a := range testApprovals {
		_, err := store.Create(a)
		if err != nil {
			log.Printf("创建测试数据失败: %v", err)
		}
	}

	// 5. filtered query
	fmt.Printf("\n5. 过滤查询演示\n")
	// filter by game
	gameApprovals, _, err := store.List(
		approvals.Filter{GameID: "game-001"},
		approvals.Page{Size: 10},
	)
	if err != nil {
		return fmt.Errorf("按游戏过滤失败: %v", err)
	}
	fmt.Printf("   game-001 的审批: %d\n", len(gameApprovals))

	// filter by state
	rejected, _, err := store.List(
		approvals.Filter{State: "approved"},
		approvals.Page{Size: 10},
	)
	if err != nil {
		return fmt.Errorf("按状态过滤失败: %v", err)
	}
	fmt.Printf("   已批准的审批: %d\n", len(rejected))

	// 6. approval operations
	fmt.Printf("\n6. 执行审批操作\n")
	fmt.Printf("   批准审批: %s\n", approval.ID)
	approved, err := store.Approve(approval.ID, "demo-admin")
	if err != nil {
		return fmt.Errorf("批准失败: %v", err)
	}
	fmt.Printf("   新状态: %s\n", approved.State)
	fmt.Printf("   更新时间: %s\n", approved.UpdatedAt.Format("2006-01-02 15:04:05"))

	// reject another approval
	fmt.Printf("\n   拒绝审批: %s\n", testApprovals[0].ID)
	rejectedApproval, err := store.Reject(testApprovals[0].ID, "缺少必要信息", "demo-admin")
	if err != nil {
		return fmt.Errorf("拒绝失败: %v", err)
	}
	fmt.Printf("   新状态: %s\n", rejectedApproval.State)
	fmt.Printf("   拒绝原因: %s\n", rejectedApproval.Reason)

	// 7. statistics
	fmt.Printf("\n7. 最终统计\n")
	pendingCount, _, _ := store.List(
		approvals.Filter{State: "pending"},
		approvals.Page{Size: 1},
	)
	approvedCount, _, _ := store.List(
		approvals.Filter{State: "approved"},
		approvals.Page{Size: 1},
	)
	rejectedCount, _, _ := store.List(
		approvals.Filter{State: "rejected"},
		approvals.Page{Size: 1},
	)

	_, total, err = store.List(approvals.Filter{}, approvals.Page{Size: 1})
	if err != nil {
		return fmt.Errorf("获取总数失败: %v", err)
	}

	fmt.Printf("   待审批: %d\n", len(pendingCount))
	fmt.Printf("   已批准: %d\n", len(approvedCount))
	fmt.Printf("   已拒绝: %d\n", len(rejectedCount))
	fmt.Printf("   总计: %d\n", total)

	fmt.Println("\n=== 演示完成 ===")
	return nil
}
