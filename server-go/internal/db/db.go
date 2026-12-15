package db

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hmimg-server-go/internal/config"

	"github.com/glebarez/sqlite"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 连接超时与连接池参数
const (
	connectTimeout = 5 * time.Second
	maxOpenConns   = 100
	maxIdleConns   = 10
	connMaxLife    = 30 * time.Minute
	connMaxIdle    = 5 * time.Minute

	// SQLite 写入遇到锁时的等待时间；超过后才会向调用方返回 "database is locked"
	sqliteBusyTimeoutMs = 5000
)

// Open 根据配置创建并返回 GORM 数据库连接实例
// 支持 MySQL、PostgreSQL 和 SQLite（单文件，无需数据库服务）三种驱动
//
// 连接串不手工拼接：用户名、密码中含 @ : / ? 等字符时，手工拼接会产生无法解析的连接串
func Open(cfg config.Config) (*gorm.DB, error) {
	driver := strings.ToLower(cfg.DBDriver)
	gormCfg := &gorm.Config{Logger: logger.Default.LogMode(logger.Warn)}

	var (
		gdb *gorm.DB
		err error
	)
	switch driver {
	case "mysql", "mysql2":
		gdb, err = gorm.Open(mysql.Open(mysqlDSN(cfg)), gormCfg)
	case "pg", "postgres", "postgresql":
		gdb, err = gorm.Open(postgres.Open(postgresDSN(cfg)), gormCfg)
	case "sqlite", "sqlite3":
		gdb, err = openSQLite(cfg)
	default:
		return nil, fmt.Errorf("unsupported DB_DRIVER: %s", cfg.DBDriver)
	}
	if err != nil {
		return nil, err
	}
	configurePool(gdb)
	return gdb, nil
}

// openSQLite 打开单文件 SQLite 数据库：DB_NAME 即文件路径，父目录不存在时自动创建
//
// 纯 Go 驱动（modernc.org/sqlite），不需要 CGO，方便交叉编译出单文件可执行程序。
// WAL 模式允许读写并发；busy_timeout 让并发写入排队等待而不是立刻报错
func openSQLite(cfg config.Config) (*gorm.DB, error) {
	path := strings.TrimSpace(cfg.DBName)
	if path == "" {
		path = filepath.Join("data", "hmimg.db")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create sqlite directory: %w", err)
		}
	}
	// 统一用正斜杠，避免 Windows 路径里的反斜杠被当作转义符
	dsn := filepath.ToSlash(path) +
		"?_pragma=busy_timeout(" + strconv.Itoa(sqliteBusyTimeoutMs) + ")" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=foreign_keys(1)"
	gdb, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Warn)})
	if err != nil {
		return nil, err
	}
	// SQLite 同一时刻只允许一个写入者；连接过多只会增加锁竞争，限制为少量连接
	if sqlDB, err := gdb.DB(); err == nil {
		sqlDB.SetMaxOpenConns(4)
		sqlDB.SetMaxIdleConns(4)
	}
	return gdb, nil
}

// mysqlDSN 使用驱动提供的配置对象生成连接串
//
// parseTime=true 将日期解析为 time.Time；charset=utf8mb4 支持 Emoji 等字符；
// loc=Local 使用本地时区；读写各设 5 秒超时，避免请求无限等待
func mysqlDSN(cfg config.Config) string {
	mc := mysqlDriver.NewConfig()
	mc.User = cfg.DBUser
	mc.Passwd = cfg.DBPass
	mc.Net = "tcp"
	mc.Addr = net.JoinHostPort(cfg.DBHost, strconv.Itoa(cfg.DBPort))
	mc.DBName = cfg.DBName
	mc.ParseTime = true
	mc.Loc = time.Local
	mc.Params = map[string]string{"charset": "utf8mb4"}
	mc.Timeout = connectTimeout
	mc.ReadTimeout = connectTimeout
	mc.WriteTimeout = connectTimeout
	return mc.FormatDSN()
}

// postgresDSN 生成 URL 形式的连接串，用户名、密码等经 URL 编码
//
// sslmode 取自 DB_SSLMODE（默认 disable）；托管数据库通常要求 require 或 verify-full
func postgresDSN(cfg config.Config) string {
	sslMode := strings.TrimSpace(cfg.DBSSLMode)
	if sslMode == "" {
		sslMode = "disable"
	}
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(cfg.DBUser, cfg.DBPass),
		Host:   net.JoinHostPort(cfg.DBHost, strconv.Itoa(cfg.DBPort)),
		Path:   cfg.DBName,
	}
	q := u.Query()
	q.Set("sslmode", sslMode)
	q.Set("connect_timeout", strconv.Itoa(int(connectTimeout/time.Second)))
	q.Set("TimeZone", "UTC")
	u.RawQuery = q.Encode()
	return u.String()
}

// configurePool 设置连接池上限与连接回收时间
func configurePool(gdb *gorm.DB) {
	sqlDB, err := gdb.DB()
	if err != nil {
		return
	}
	sqlDB.SetMaxOpenConns(maxOpenConns)
	sqlDB.SetMaxIdleConns(maxIdleConns)
	sqlDB.SetConnMaxLifetime(connMaxLife)
	sqlDB.SetConnMaxIdleTime(connMaxIdle)
}

// Ping 显式测试数据库连通性，带超时控制
func Ping(gdb *gorm.DB, timeout time.Duration) error {
	sqlDB, err := gdb.DB()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return sqlDB.PingContext(ctx)
}
