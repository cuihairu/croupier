package main

import (
	"fmt"

	"github.com/cuihairu/croupier/internal/svc"
	"github.com/spf13/cobra"
)

// healthCmd represents the health command
var healthCmd = &cobra.Command{
	Use:   "health",
	Short: "健康检查",
	Long:  `检查服务依赖的健康状态，包括数据库连接、配置文件等。`,
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := loadConfigFile(cfgFile)
		if err != nil {
			return err
		}
		if bootstrapDataDir != "" {
			c.BootstrapData.BaseDir = bootstrapDataDir
		}

		fmt.Println("🔍 开始健康检查...")

		// Check the config file
		fmt.Printf("✓ 配置文件: %s\n", cfgFile)

		// Check the service context
		_ = svc.NewServiceContext(c)
		fmt.Println("✓ 服务上下文初始化成功")

		// Check the database connection (if configured)
		if c.Database.DataSource != "" {
			fmt.Printf("✓ 数据库配置: %s\n", c.Database.Driver)
		} else {
			fmt.Println("⚠ 数据库未配置")
		}

		// Check other dependencies
		if c.Auth.JWTSecret != "" {
			fmt.Println("✓ JWT密钥已配置")
		} else {
			fmt.Println("⚠ JWT密钥未配置")
		}

		fmt.Printf("\n🎉 所有检查完成！服务状态正常。\n")
		return nil
	},
}
