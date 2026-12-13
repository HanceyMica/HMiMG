package bootstrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hmimg-server-go/internal/config"
	"hmimg-server-go/internal/models"

	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func lockConfig(dir string) config.Config {
	return config.Config{UploadDir: dir}
}

// 设置项查询必须能同时用于 MySQL 与 PostgreSQL：列名由方言加引号，不能写死反引号
// 使用 DryRun 只生成 SQL，不连接数据库
func TestSettingQueriesRenderForBothDialects(t *testing.T) {
	gormCfg := &gorm.Config{DryRun: true, DisableAutomaticPing: true}
	// WithoutQuotingCheck 让 Open 不去连接数据库，但它也会关闭引号处理，
	// 因此拿到连接对象后改回 false，再按真实规则渲染 SQL
	pgDialector := &postgres.Dialector{Config: &postgres.Config{
		DSN:                 "host=127.0.0.1 user=x dbname=x sslmode=disable",
		WithoutQuotingCheck: true,
	}}
	dialects := map[string]struct {
		dialector gorm.Dialector
		quotedKey string
	}{
		"postgres": {pgDialector, `"key"`},
		"mysql": {&mysql.Dialector{Config: &mysql.Config{
			DSN:                       "u:p@tcp(127.0.0.1:1)/x",
			SkipInitializeWithVersion: true,
		}}, "`key`"},
	}

	for name, d := range dialects {
		db, err := gorm.Open(d.dialector, gormCfg)
		if err != nil {
			t.Fatalf("%s: open: %v", name, err)
		}
		pgDialector.WithoutQuotingCheck = false

		var s models.Setting
		rendered := db.Where("? = ?", settingKeyCol, "installed").First(&s).Statement.SQL.String()
		t.Logf("%s: %s", name, rendered)
		if !strings.Contains(rendered, "WHERE "+d.quotedKey+" ") || strings.Contains(rendered, "`") && name == "postgres" {
			t.Fatalf("%s: expect the key column quoted as %s, got %q", name, d.quotedKey, rendered)
		}

		rendered = db.Where("? IN ?", settingKeyCol, []string{"a", "b"}).Find(&s).Statement.SQL.String()
		if !strings.Contains(rendered, "WHERE "+d.quotedKey+" ") {
			t.Fatalf("%s: IN query should quote the key column, got %q", name, rendered)
		}
	}
}

func TestInstallLockLifecycle(t *testing.T) {
	dir := t.TempDir()
	cfg := lockConfig(dir)

	if InstallLocked(cfg) {
		t.Fatal("fresh deployment must not be locked")
	}
	if err := CreateInstallLock(cfg); err != nil {
		t.Fatalf("create lock: %v", err)
	}
	if !InstallLocked(cfg) {
		t.Fatal("lock file should exist after CreateInstallLock")
	}

	// 重复写入不报错、不改动已存在的锁
	first, err := os.ReadFile(InstallLockPath(cfg))
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateInstallLock(cfg); err != nil {
		t.Fatalf("re-create lock: %v", err)
	}
	second, err := os.ReadFile(InstallLockPath(cfg))
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatal("existing lock file must not be modified")
	}
	if filepath.Dir(InstallLockPath(cfg)) != dir {
		t.Fatalf("lock should live in the upload directory, got %q", InstallLockPath(cfg))
	}

	// 锁文件位于上传目录之外不可见：换一个目录不应被判定为已锁定
	if InstallLocked(lockConfig(t.TempDir())) {
		t.Fatal("another upload directory must not share the lock")
	}
}
