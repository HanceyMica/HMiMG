package db

import (
	"path/filepath"
	"testing"

	"hmimg-server-go/internal/config"
)

// TestOpenSQLiteCreatesFile 只设 DB_DRIVER=sqlite 时应能在 DB_NAME 指定的路径建库并建表，
// 父目录不存在时自动创建
func TestOpenSQLiteCreatesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "hmimg.db")
	gdb, err := Open(config.Config{DBDriver: "sqlite", DBName: path})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() {
		if sqlDB, err := gdb.DB(); err == nil {
			_ = sqlDB.Close()
		}
	}()

	if err := gdb.Exec("CREATE TABLE probe (id INTEGER PRIMARY KEY)").Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	if err := gdb.Exec("INSERT INTO probe DEFAULT VALUES").Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
	var journal string
	if err := gdb.Raw("PRAGMA journal_mode").Scan(&journal).Error; err != nil || journal != "wal" {
		t.Fatalf("expected WAL journal mode, got %q err=%v", journal, err)
	}
}

// TestOpenRejectsUnknownDriver 未知驱动返回明确错误
func TestOpenRejectsUnknownDriver(t *testing.T) {
	if _, err := Open(config.Config{DBDriver: "oracle"}); err == nil {
		t.Fatal("expected error for unsupported driver")
	}
}
