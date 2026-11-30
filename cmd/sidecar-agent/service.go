package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kardianos/service"
	"github.com/spf13/cobra"
)

var (
	serviceName        string
	serviceDisplayName string
	serviceDescription string
	serviceConfigDir   string
)

func init() {
	// Default service config
	serviceName = "CroupierAgent"
	serviceDisplayName = "Croupier Agent - Game Operations Control Plane Agent"
	serviceDescription = "Croupier Agent 用于与游戏实例交互、分发作业以及上报指标"
	serviceConfigDir = defaultConfigDir()

	// Service command
	serviceCmd := &cobra.Command{
		Use:   "service",
		Short: "系统服务管理",
		Long:  `管理系统服务的安装、卸载、启动、停止等操作`,
	}

	// Install command
	installCmd := &cobra.Command{
		Use:   "install",
		Short: "安装为系统服务",
		Long:  `将当前程序安装为系统服务，支持开机自启动`,
		RunE:  runServiceInstall,
	}
	installCmd.Flags().StringVar(&serviceName, "name", serviceName, "服务名称")
	installCmd.Flags().StringVar(&serviceDisplayName, "display-name", serviceDisplayName, "服务显示名称")
	installCmd.Flags().StringVar(&serviceDescription, "description", serviceDescription, "服务描述")
	installCmd.Flags().StringVar(&serviceConfigDir, "config-dir", serviceConfigDir, "配置文件目录")

	// Uninstall command
	uninstallCmd := &cobra.Command{
		Use:   "uninstall",
		Short: "卸载系统服务",
		Long:  `从系统中卸载已安装的服务`,
		RunE:  runServiceUninstall,
	}

	// Start command
	startCmd := &cobra.Command{
		Use:   "start",
		Short: "启动服务",
		Long:  `启动已安装的系统服务`,
		RunE:  runServiceStart,
	}

	// Stop command
	stopCmd := &cobra.Command{
		Use:   "stop",
		Short: "停止服务",
		Long:  `停止正在运行的服务`,
		RunE:  runServiceStop,
	}

	// Restart command
	restartCmd := &cobra.Command{
		Use:   "restart",
		Short: "重启服务",
		Long:  `重启正在运行的服务`,
		RunE:  runServiceRestart,
	}

	// Status command
	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "查看服务状态",
		Long:  `显示服务的当前运行状态`,
		RunE:  runServiceStatus,
	}

	// Run command (invoked by the service manager)
	runCmd := &cobra.Command{
		Use:    "run",
		Short:  "运行服务 (由系统服务管理器调用)",
		Hidden: true,
		RunE:   runServiceRun,
	}

	serviceCmd.AddCommand(installCmd)
	serviceCmd.AddCommand(uninstallCmd)
	serviceCmd.AddCommand(startCmd)
	serviceCmd.AddCommand(stopCmd)
	serviceCmd.AddCommand(restartCmd)
	serviceCmd.AddCommand(statusCmd)
	serviceCmd.AddCommand(runCmd)

	rootCmd.AddCommand(serviceCmd)
}

// croupierAgentService implements service.Interface
type croupierAgentService struct {
	ctx     context.Context
	cancel  context.CancelFunc
	cfgFile string
	// done closes after all of Start's background runner goroutines have finished (runAgent returned,
	// its defer teardown completed and the start/failure log written); Stop waits on it for the runner to go quiet.
	done chan struct{}
	// runErr records runAgent's returned error (nil = clean exit). Start's background
	// goroutine writes it before close(done), and Stop reads it after receiving done — close and
	// receive establish happens-before, so the read is race-free (AUD-004).
	runErr error
	// stopTimeout bounds how long Stop waits for the background runner to go quiet; on timeout it
	// returns an error instead of faking success (AUD-004). Defaults to 15s; tests inject a short value to drive the timeout branch.
	stopTimeout time.Duration
}

func newAgentService(cfgFile string) *croupierAgentService {
	ctx, cancel := context.WithCancel(context.Background())
	return &croupierAgentService{
		ctx:         ctx,
		cancel:      cancel,
		cfgFile:     cfgFile,
		done:        make(chan struct{}),
		stopTimeout: 15 * time.Second,
	}
}

// Start is called by the service manager
func (s *croupierAgentService) Start(svc service.Service) error {
	// Set the global config file
	if s.cfgFile != "" {
		cfgFile = s.cfgFile
	}

	s.logger("info", "Croupier Agent 服务启动中...")

	// Start the agent. The seam variable is read once in Start's synchronous section; the goroutine uses only the local
	// copy: test injection/restoration of runAgentFunc does not race with the background goroutine.
	runFn := runAgentFunc
	go func() {
		err := runFn()
		if err != nil {
			s.logger("error", fmt.Sprintf("Agent 启动失败: %v", err))
			// Record runErr before closing done: Stop uses it after done to distinguish "runner exited with
			// an error" from "clean exit" (AUD-004). close(done) establishes happens-
			// before, making Stop's read of runErr safe.
			s.runErr = err
			// Close done before triggering Stop: svc.Stop waits on done, so without closing it first,
			// a Stop initiated from within this goroutine would deadlock with itself (the 15s fallback does not fix the semantics).
			close(s.done)
			// Startup failed; stop the service
			_ = svc.Stop()
			return
		}
		s.logger("info", "Croupier Agent 服务已启动")
		close(s.done)
	}()

	// Wait for context cancellation
	go func() {
		<-s.ctx.Done()
		_ = svc.Stop()
	}()

	return nil
}

// Stop is called by the service manager. Three outcomes (AUD-004):
//   - Clean exit (runAgent returns nil): log "stopped", return nil;
//   - Runner exits with an error (runAgent returns err): log and return that error (the service manager
//     sees non-nil via kardianos run() and no longer disguises failure as a clean stop);
//   - Timeout (done not closed within stopTimeout, runner still alive): log and return a
//     recognizable timeout error.
func (s *croupierAgentService) Stop(svc service.Service) error {
	s.logger("info", "Croupier Agent 服务停止中...")
	s.cancel()
	// Wait for the background runner to go quiet (including runAgent's defer teardown and final log) before returning:
	// otherwise the runner's tail can keep writing stdout / tearing down the App after Stop (proven by full -race run,
	// racing with later test cases that swap os.Stdout or read local listeners). The timeout fallback prevents hanging;
	// on the failure branch the runner itself triggers Stop, done is already closed, so no mutual wait occurs.
	timer := time.NewTimer(s.stopTimeout)
	defer timer.Stop()
	select {
	case <-s.done:
		if s.runErr != nil {
			s.logger("error", fmt.Sprintf("Agent runner 以错误退出: %v", s.runErr))
			return fmt.Errorf("agent runner 以错误退出: %w", s.runErr)
		}
		s.logger("info", "Croupier Agent 服务已停止")
		return nil
	case <-timer.C:
		s.logger("error", fmt.Sprintf("停止超时：后台 runner 在 %s 内未退出", s.stopTimeout))
		return errors.New("agent 停止超时：后台 runner 未退出")
	}
}

func (s *croupierAgentService) logger(level, msg string) {
	// Simple log output, since the main logging system may not be initialized yet
	timestamp := time.Now().Format("2006-01-02 15:04:05")
	fmt.Printf("[%s] [%s] %s\n", timestamp, level, msg)
}

// runAgentFunc is the package-level seam for runAgent (injection point for timing branches): Start's background
// goroutine runs concurrently with test global cleanup, so tests inject a replacement that never reads globals to
// eliminate data races.
var runAgentFunc = runAgent

// newKardianosService is the package-level seam for service.New: tests inject a fake to drive
// runServiceStatus's three-state output and platform hint branches (environment-branch injection point, without touching
// systemd）。
var newKardianosService = service.New

// platformFamily normalizes kardianos platform strings to OS families. service.Platform() returns
// "linux-systemd" in linux+systemd environments ("darwin-launchd" on darwin, "windows-service" on
// windows), so exact comparisons with "linux"/"windows" are always false — this once caused
// the systemd unit's network-online dependency and croupier run user to never be written. Unrecognized
// platform strings are returned as-is.
func platformFamily(p string) string {
	for _, family := range []string{"linux", "windows", "darwin"} {
		if strings.HasPrefix(p, family) {
			return family
		}
	}
	return p
}

// Create service object
func createService() (service.Service, error) {
	// Determine executable path
	execPath, err := os.Executable()
	// os.Executable always succeeds for the current process; the err branch is defensive only
	// （coverage-exemptions.md cmd-6）。
	if err != nil {
		return nil, fmt.Errorf("无法获取可执行文件路径: %w", err)
	}

	// Determine config file path
	configPath := serviceConfigDir
	if configPath == "" {
		configPath = defaultConfigDir()
	}
	if !filepath.IsAbs(configPath) {
		// For a relative path, convert to absolute. If Abs fails (e.g. cwd was deleted),
		// fall back to joining "executable sibling directory" — Abs's result must be captured in a separate variable,
		// otherwise returning err resets configPath and silently drops the relative directory during the join.
		absPath, err := filepath.Abs(configPath)
		if err != nil {
			returnPath, err := filepath.Abs(execPath)
			// execPath is already absolute, so Abs just Cleans it and returns
			// (no Getwd lookup), always successful (coverage-exemptions.md cmd-6).
			if err != nil {
				return nil, fmt.Errorf("无法转换配置路径: %w", err)
			}
			absPath = filepath.Join(filepath.Dir(returnPath), configPath)
		}
		configPath = absPath
	}

	// Config file path
	cfgFile := filepath.Join(configPath, "agent.yaml")
	if cfgFileFlag := getFlagValue("config"); cfgFileFlag != "" {
		cfgFile = cfgFileFlag
	}

	// Service arguments: use the "run" subcommand
	svcConfig := &service.Config{
		Name:        serviceName,
		DisplayName: serviceDisplayName,
		Description: serviceDescription,
		Executable:  execPath,
		Arguments:   []string{"--config", cfgFile, "service", "run"},
	}

	// Platform-specific config (the windows branch is cross-platform surface, unreachable in linux test
	// coverage-exemptions.md cmd-6）
	if platformFamily(service.Platform()) == "windows" {
		// Windows: set to auto-start
		svcConfig.Option = service.KeyValue{
			"StartType": "auto",
		}
	}

	if platformFamily(service.Platform()) == "linux" {
		svcConfig.Dependencies = []string{
			"After=network-online.target",
			"Wants=network-online.target",
		}
		svcConfig.UserName = "croupier"
	}

	// Create service object
	svc, err := newKardianosService(nil, svcConfig)
	if err != nil {
		return nil, fmt.Errorf("创建服务对象失败: %w", err)
	}

	return svc, nil
}

func runServiceInstall(cmd *cobra.Command, args []string) error {
	serviceName, _ = cmd.Flags().GetString("name")
	serviceDisplayName, _ = cmd.Flags().GetString("display-name")
	serviceDescription, _ = cmd.Flags().GetString("description")
	serviceConfigDir, _ = cmd.Flags().GetString("config-dir")

	svc, err := createService()
	if err != nil {
		return fmt.Errorf("创建服务失败: %w", err)
	}

	// Check whether the service already exists
	status, err := svc.Status()
	if err == nil && status != service.StatusUnknown {
		return fmt.Errorf("服务 '%s' 已存在 (状态: %d)", serviceName, status)
	}

	// Install the service
	fmt.Printf("正在安装服务 '%s'...\n", serviceName)
	fmt.Printf("  可执行文件: %s\n", svc.Platform()[:1])
	fmt.Printf("  配置目录: %s\n", serviceConfigDir)

	if err := svc.Install(); err != nil {
		return fmt.Errorf("安装服务失败: %w", err)
	}

	fmt.Printf("✅ 服务 '%s' 安装成功\n", serviceName)
	fmt.Println("\n后续操作:")
	fmt.Printf("  启动服务:   %s service start\n", rootCmd.Name())
	fmt.Printf("  查看状态:   %s service status\n", rootCmd.Name())
	fmt.Printf("  停止服务:   %s service stop\n", rootCmd.Name())
	fmt.Printf("  卸载服务:   %s service uninstall\n", rootCmd.Name())

	return nil
}

func runServiceUninstall(cmd *cobra.Command, args []string) error {
	svc, err := createService()
	if err != nil {
		return fmt.Errorf("创建服务失败: %w", err)
	}

	// Check service status
	status, err := svc.Status()
	if err != nil {
		return fmt.Errorf("查询服务状态失败: %w", err)
	}

	if status == service.StatusUnknown {
		return fmt.Errorf("服务 '%s' 不存在", serviceName)
	}

	// If the service is running, stop it first
	if status == service.StatusRunning {
		fmt.Printf("正在停止服务 '%s'...\n", serviceName)
		if err := svc.Stop(); err != nil {
			return fmt.Errorf("停止服务失败: %w", err)
		}
		time.Sleep(2 * time.Second)
	}

	// Uninstall the service
	fmt.Printf("正在卸载服务 '%s'...\n", serviceName)
	if err := svc.Uninstall(); err != nil {
		return fmt.Errorf("卸载服务失败: %w", err)
	}

	fmt.Printf("✅ 服务 '%s' 已卸载\n", serviceName)
	return nil
}

func runServiceStart(cmd *cobra.Command, args []string) error {
	svc, err := createService()
	if err != nil {
		return fmt.Errorf("创建服务失败: %w", err)
	}

	// Check service status
	status, err := svc.Status()
	if err != nil {
		return fmt.Errorf("查询服务状态失败: %w", err)
	}

	if status == service.StatusUnknown {
		return fmt.Errorf("服务 '%s' 不存在，请先执行: %s service install", serviceName, rootCmd.Name())
	}

	if status == service.StatusRunning {
		fmt.Printf("服务 '%s' 已在运行中\n", serviceName)
		return nil
	}

	// Start the service
	fmt.Printf("正在启动服务 '%s'...\n", serviceName)
	if err := svc.Start(); err != nil {
		return fmt.Errorf("启动服务失败: %w", err)
	}

	fmt.Printf("✅ 服务 '%s' 已启动\n", serviceName)
	return nil
}

func runServiceStop(cmd *cobra.Command, args []string) error {
	svc, err := createService()
	if err != nil {
		return fmt.Errorf("创建服务失败: %w", err)
	}

	// Check service status
	status, err := svc.Status()
	if err != nil {
		return fmt.Errorf("查询服务状态失败: %w", err)
	}

	if status == service.StatusUnknown {
		return fmt.Errorf("服务 '%s' 不存在", serviceName)
	}

	if status == service.StatusStopped {
		fmt.Printf("服务 '%s' 已停止\n", serviceName)
		return nil
	}

	// Stop the service
	fmt.Printf("正在停止服务 '%s'...\n", serviceName)
	if err := svc.Stop(); err != nil {
		return fmt.Errorf("停止服务失败: %w", err)
	}

	fmt.Printf("✅ 服务 '%s' 已停止\n", serviceName)
	return nil
}

func runServiceRestart(cmd *cobra.Command, args []string) error {
	svc, err := createService()
	if err != nil {
		return fmt.Errorf("创建服务失败: %w", err)
	}

	// Check service status
	status, err := svc.Status()
	if err != nil {
		return fmt.Errorf("查询服务状态失败: %w", err)
	}

	if status == service.StatusUnknown {
		return fmt.Errorf("服务 '%s' 不存在", serviceName)
	}

	fmt.Printf("正在重启服务 '%s'...\n", serviceName)

	// Stop first
	if status == service.StatusRunning {
		if err := svc.Stop(); err != nil {
			return fmt.Errorf("停止服务失败: %w", err)
		}
		time.Sleep(2 * time.Second)
	}

	// then start
	if err := svc.Start(); err != nil {
		return fmt.Errorf("启动服务失败: %w", err)
	}

	fmt.Printf("✅ 服务 '%s' 已重启\n", serviceName)
	return nil
}

func runServiceStatus(cmd *cobra.Command, args []string) error {
	svc, err := createService()
	if err != nil {
		return fmt.Errorf("创建服务失败: %w", err)
	}

	// Get service status
	status, err := svc.Status()
	if err != nil {
		return fmt.Errorf("查询服务状态失败: %w", err)
	}

	fmt.Printf("服务名称: %s\n", serviceName)
	fmt.Printf("显示名称: %s\n", serviceDisplayName)
	fmt.Printf("状态: ")

	switch status {
	case service.StatusRunning:
		fmt.Println("运行中 ✓")
	case service.StatusStopped:
		fmt.Println("已停止")
	case service.StatusUnknown:
		fmt.Println("未安装")
		fmt.Printf("\n请先执行: %s service install\n", rootCmd.Name())
		return nil
	}

	// Get platform-specific information
	fmt.Printf("平台: %s\n", svc.Platform())

	// Windows extra information
	if platformFamily(svc.Platform()) == "windows" {
		if status == service.StatusRunning {
			fmt.Printf("\n管理命令:\n")
			fmt.Printf("  PowerShell: Get-Service %s\n", serviceName)
			fmt.Printf("  控制面板: services.msc\n")
		}
	}

	// Linux extra information
	if platformFamily(svc.Platform()) == "linux" {
		fmt.Printf("\n管理命令:\n")
		fmt.Printf("  systemctl status %s\n", serviceName)
		fmt.Printf("  journalctl -u %s -f\n", serviceName)
	}

	return nil
}

func runServiceRun(cmd *cobra.Command, args []string) error {
	// Determine config file path
	cfgFilePath := serviceConfigDir
	if cfgFilePath == "" {
		cfgFilePath = defaultConfigDir()
	}
	cfgFile = filepath.Join(cfgFilePath, "agent.yaml")

	// Check whether the config file exists
	if _, err := os.Stat(cfgFile); os.IsNotExist(err) {
		return fmt.Errorf("配置文件不存在: %s\n请先创建配置文件或安装服务", cfgFile)
	}

	// Create service object
	svcObj := newAgentService(cfgFile)

	// Run via kardianos/service
	// This blocks until the service stops
	s, err := createService()
	if err != nil {
		return fmt.Errorf("创建服务对象失败: %w", err)
	}

	// Use kardianos/service's control mechanism
	errChan := make(chan error, 1)

	go func() {
		errChan <- svcObj.Start(s)
	}()

	// Wait for a system stop signal
	return <-errChan
}

// defaultConfigDir returns the default config directory
// Priority: environment variable > etc next to executable > system config directory
func defaultConfigDir() string {
	// 1. Environment variable first
	if dir := os.Getenv("CROUPIER_CONFIG_DIR"); dir != "" {
		return dir
	}

	// 2. Use the etc directory next to the executable
	if execPath, err := os.Executable(); err == nil {
		execDir := filepath.Dir(execPath)
		etcDir := filepath.Join(execDir, "etc")
		// Check whether the etc directory exists
		if info, err := os.Stat(etcDir); err == nil && info.IsDir() {
			return etcDir
		}
	}

	// 3. Fall back to the system config directory (the windows/darwin cases are cross-platform surface;
	//    unreachable in linux test environments, coverage-exemptions.md cmd-6)
	switch platformFamily(service.Platform()) {
	case "windows":
		return "C:\\ProgramData\\Croupier\\config"
	case "darwin":
		return "/etc/croupier"
	default: // linux
		return "/etc/croupier"
	}
}

// getFlagValue reads a command-line flag value
func getFlagValue(name string) string {
	// Parse from command-line arguments
	args := os.Args[1:]
	for i, arg := range args {
		if arg == "--"+name || arg == "-"+name[:1] {
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				return args[i+1]
			}
		}
		if strings.HasPrefix(arg, "--"+name+"=") {
			_, value, _ := strings.Cut(arg, "=")
			return value
		}
	}
	return ""
}
