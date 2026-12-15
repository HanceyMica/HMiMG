package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"hmimg-server-go/internal/bootstrap"
	"hmimg-server-go/internal/config"
	"hmimg-server-go/internal/db"
	"hmimg-server-go/internal/dbstate"
	"hmimg-server-go/internal/server"

	"github.com/gin-gonic/gin"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	// gin 在包初始化时就读取 GIN_MODE，此时 .env 尚未加载；
	// 这里按（可能来自 .env 的）最终值重新设置，让单文件部署也能通过 .env 关闭 debug 日志
	if mode := strings.TrimSpace(os.Getenv("GIN_MODE")); mode != "" {
		gin.SetMode(mode)
	}

	if err := bootstrap.EnsureUploadDir(cfg); err != nil {
		log.Fatal(err)
	}
	// 上传目录不可写时直接终止启动，避免启动成功但所有上传都失败
	if !bootstrap.UploadDirWritable(cfg) {
		log.Fatalf("Upload directory is not writable: %s "+
			"(if this is an existing Docker volume, run once: "+
			"docker compose run --rm --no-deps --user root --entrypoint sh hmimg -c \"chown -R app:app /app/uploads\")", cfg.UploadDir)
	}

	initDatabase(cfg)

	r := server.NewRouter(cfg)

	// 显式设置超时，防止慢连接耗尽资源
	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       ioTimeout(cfg.MaxUploadBytes),
		WriteTimeout:      ioTimeout(cfg.MaxUploadBytes),
		IdleTimeout:       120 * time.Second,
	}

	// 收到终止信号后不再接收新连接，并给进行中的请求留出完成时间（例如正在写入的上传）
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("HTTP server shutdown: %v", err)
		}
	}()

	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	log.Println("HTTP server stopped")
}

// ioTimeout 返回读写请求/响应体（含上传文件）的超时时间
//
// 超时覆盖整个传输过程。固定值会让慢速网络上的大文件在中途断开，
// 因此按上传上限估算：基础 60 秒，另按 1MB/s 的最低速度为每兆字节增加 1 秒，上限 10 分钟
func ioTimeout(maxUploadBytes int64) time.Duration {
	t := 60*time.Second + time.Duration(maxUploadBytes>>20)*time.Second
	if t > 10*time.Minute {
		return 10 * time.Minute
	}
	return t
}

// initDatabase 按配置初始化数据库并判定安装状态
//
// 安装状态由两部分共同决定：
//   - 安装锁文件（位于上传目录，独立于数据库）
//   - 数据库中的 installed 标志
//
// 锁文件存在即视为已安装：此后即使数据库连接失败，安装向导也不会重新开放。
// 确需重装时设置 ALLOW_REINSTALL=true，或删除上传目录下的锁文件。
//
// 数据库有三种情形：
//  1. 未配置 DB（.env 无 DB_*）→ 安装模式，向导从数据库步骤开始
//  2. 已配置但连接失败 → 安装模式（向导展示连接错误，可重新提交配置）
//  3. 连接成功 → AutoMigrate（幂等，兼顾建表与升级）后判定安装状态：
//     已安装 / 旧部署回填 / 未安装（向导从管理员步骤续起）
func initDatabase(cfg config.Config) {
	if bootstrap.InstallLocked(cfg) && !cfg.AllowReinstall {
		dbstate.SetInstalled(true)
	}
	if cfg.AllowReinstall {
		log.Println("WARNING: ALLOW_REINSTALL is enabled; the installer is not protected by the install lock")
	}

	if !cfg.DBConfigured {
		logInstallerState("no database configured")
		return
	}

	database, err := db.Open(cfg)
	if err != nil {
		dbstate.SetDBError(err.Error())
		logInstallerState(err.Error())
		return
	}
	if err := db.Ping(database, 5*time.Second); err != nil {
		dbstate.SetDBError(err.Error())
		logInstallerState(err.Error())
		return
	}

	dbstate.SetDB(database)
	dbstate.SetDBError("")

	if err := bootstrap.AutoMigrate(database); err != nil {
		log.Fatalf("Database migration failed: %v", err)
	}

	if !dbstate.Installed() && bootstrap.IsInstalled(database) {
		dbstate.SetInstalled(true)
	}

	// 旧版本部署兼容：有用户数据但无安装标志 → 自动补锁
	if !dbstate.Installed() {
		if step, err := bootstrap.GetSetting(database, "install_step"); err == nil && step == "" {
			if bootstrap.LegacyHasUsers(database) {
				if err := bootstrap.MarkInstalled(database); err != nil {
					log.Fatalf("Failed to mark existing deployment as installed: %v", err)
				}
				dbstate.SetInstalled(true)
				log.Println("Existing deployment detected; installer locked")
			}
		}
	}

	// 已安装的实例补写锁文件，供数据库不可用时判定安装状态
	if dbstate.Installed() {
		if err := bootstrap.CreateInstallLock(cfg); err != nil {
			log.Printf("WARNING: failed to write install lock file (%v); "+
				"the installer will reopen if the database becomes unreachable", err)
		}
		return
	}

	log.Println("Not installed yet; open /install to complete setup")
}

// logInstallerState 记录数据库不可用时的安装向导状态
func logInstallerState(reason string) {
	if dbstate.Installed() {
		log.Printf("Database unavailable (%v); installer stays closed because the install lock exists. "+
			"Set ALLOW_REINSTALL=true to reconfigure", reason)
		return
	}
	log.Printf("Database unavailable (%v); installer mode active, open /install to reconfigure", reason)
}
