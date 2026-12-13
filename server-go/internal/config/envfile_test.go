package config

import (
	"os"
	"strings"
	"testing"
)

// withEnvFile 在临时工作目录中放入初始 .env，测试结束后恢复工作目录和相关环境变量
func withEnvFile(t *testing.T, content string) {
	t.Helper()
	t.Chdir(t.TempDir())
	if content != "" {
		if err := os.WriteFile(".env", []byte(content), 0o600); err != nil {
			t.Fatalf("write .env: %v", err)
		}
	}
	for _, k := range []string{"DB_DRIVER", "DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME"} {
		t.Setenv(k, "")
	}
}

func readEnv(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(".env")
	if err != nil {
		t.Fatalf("read .env: %v", err)
	}
	return string(b)
}

func TestSaveDatabaseConfigCreatesFile(t *testing.T) {
	withEnvFile(t, "")
	err := SaveDatabaseConfig(DatabaseConfig{Driver: "postgres", Host: "db", Port: 5432,
		User: "hmimg", Pass: "secret", Name: "hmimg_db"})
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	got := readEnv(t)
	for _, want := range []string{"DB_DRIVER=postgres", "DB_HOST=db", "DB_PORT=5432",
		"DB_USER=hmimg", "DB_PASSWORD=secret", "DB_NAME=hmimg_db"} {
		if !strings.Contains(got, want) {
			t.Errorf(".env missing %q:\n%s", want, got)
		}
	}
	if !strings.HasSuffix(got, "\n") || strings.HasSuffix(got, "\n\n") {
		t.Errorf("file should end with exactly one newline, got %q", got[len(got)-3:])
	}
	if os.Getenv("DB_PASSWORD") != "secret" {
		t.Errorf("DB_PASSWORD env = %q", os.Getenv("DB_PASSWORD"))
	}
}

// TestSaveDatabaseConfigPreservesUserContent 安装向导改写数据库配置时，不能破坏用户写在 .env 里的
// 注释、空行和其他配置项，也不能留下重复的 DB_* 行；原有换行风格保持不变
func TestSaveDatabaseConfigPreservesUserContent(t *testing.T) {
	original := "# HMiMG config\r\n\r\nPORT=9108\r\n# database settings below\r\nDB_DRIVER=mysql\r\n" +
		"DB_HOST=old-host\r\nDB_PASSWORD=old\r\nexport DB_NAME=old_db\r\n\r\nJWT_SECRET=0123456789abcdef0123456789abcdef\r\n" +
		"KEEP_IMAGE_METADATA=true\r\n"
	withEnvFile(t, original)

	err := SaveDatabaseConfig(DatabaseConfig{Driver: "postgres", Host: "new-host", Port: 5432,
		User: "u", Pass: "p", Name: "new_db"})
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	got := readEnv(t)

	if strings.Contains(got, "old-host") || strings.Contains(got, "old_db") || strings.Contains(got, "DB_PASSWORD=old") {
		t.Errorf("stale database settings left behind:\n%s", got)
	}
	for _, key := range []string{"DB_DRIVER", "DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME"} {
		if n := strings.Count(got, "\n"+key+"="); n != 1 {
			t.Errorf("%s appears %d times, want 1:\n%s", key, n, got)
		}
	}
	for _, want := range []string{"# HMiMG config", "# database settings below", "PORT=9108",
		"JWT_SECRET=0123456789abcdef0123456789abcdef", "KEEP_IMAGE_METADATA=true"} {
		if !strings.Contains(got, want) {
			t.Errorf("user content %q was lost:\n%s", want, got)
		}
	}
	if !strings.Contains(got, "\r\n") || strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
		t.Errorf("CRLF line endings not preserved:\n%q", got)
	}
	if n := strings.Count(got, "\r\n\r\n\r\n"); n > 0 {
		t.Errorf("blank lines changed:\n%q", got)
	}
}

// TestEnvValueRoundTrip 写入后重新加载，含首尾空白、引号、反斜杠、# 的密码必须原样读回。
// 回归用例：此前加载时会去掉首尾空白并剥掉引号，导致这类密码在重启后连不上数据库
func TestEnvValueRoundTrip(t *testing.T) {
	passwords := []string{
		"plain",
		" leading-and-trailing ",
		`"quoted"`,
		`'single'`,
		`back\slash and "quote"`,
		`p@ss #word=1`,
		`\`,
	}
	for _, pw := range passwords {
		pw := pw
		t.Run(pw, func(t *testing.T) {
			withEnvFile(t, "PORT=9108\n")
			if err := SaveDatabaseConfig(DatabaseConfig{Driver: "mysql", Host: "h", Port: 3306,
				User: "u", Pass: pw, Name: "db"}); err != nil {
				t.Fatalf("save: %v", err)
			}

			if got := os.Getenv("DB_PASSWORD"); got != pw {
				t.Fatalf("env after save = %q", got)
			}
			// 模拟重启：清空环境变量后从文件重新加载
			for _, k := range []string{"DB_DRIVER", "DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME"} {
				t.Setenv(k, "")
			}
			if err := loadDotEnvIfExists(".env"); err != nil {
				t.Fatalf("load: %v", err)
			}
			if got := os.Getenv("DB_PASSWORD"); got != pw {
				t.Errorf("after reload = %q\nfile:\n%s", got, readEnv(t))
			}
			if got := readEnvFileValue(".env", "DB_PASSWORD"); got != pw {
				t.Errorf("readEnvFileValue = %q", got)
			}
		})
	}
}

// TestEnvValueRejectsLineBreaks 含换行的值不能写入，否则会在文件里被截断成两行
func TestEnvValueRejectsLineBreaks(t *testing.T) {
	withEnvFile(t, "PORT=9108\n")
	before := readEnv(t)
	for _, bad := range []string{"a\nb", "a\rb"} {
		if err := SaveDatabaseConfig(DatabaseConfig{Driver: "mysql", Host: "h", Port: 3306,
			User: "u", Pass: bad, Name: "db"}); err == nil {
			t.Errorf("password %q: expected an error", bad)
		}
		if err := persistEnvValue(".env", "SOME_KEY", bad); err == nil {
			t.Errorf("persistEnvValue %q: expected an error", bad)
		}
	}
	if readEnv(t) != before {
		t.Errorf("file was modified by a rejected write:\n%s", readEnv(t))
	}
}

// TestLoadDotEnvLegacyFormats 兼容未加引号的既有写法
func TestLoadDotEnvLegacyFormats(t *testing.T) {
	withEnvFile(t, strings.Join([]string{
		"# comment",
		"",
		"export A_KEY=value-a",
		"B_KEY=  spaced  ",
		`C_KEY="double"`,
		"D_KEY='single'",
		"E_KEY=a=b",
		"E_KEY=ignored-duplicate",
		"NOT_A_LINE",
	}, "\n"))
	for _, k := range []string{"A_KEY", "B_KEY", "C_KEY", "D_KEY", "E_KEY"} {
		t.Setenv(k, "")
	}
	if err := loadDotEnvIfExists(".env"); err != nil {
		t.Fatalf("load: %v", err)
	}
	want := map[string]string{"A_KEY": "value-a", "B_KEY": "spaced", "C_KEY": "double",
		"D_KEY": "single", "E_KEY": "a=b"}
	for k, w := range want {
		if got := os.Getenv(k); got != w {
			t.Errorf("%s = %q, want %q", k, got, w)
		}
	}
}

// TestPersistEnvValueUpdatesInPlaceAndKeepsCRLF persistEnvValue 原位替换已有键，保留其他内容与换行风格
func TestPersistEnvValueUpdatesInPlaceAndKeepsCRLF(t *testing.T) {
	withEnvFile(t, "# head\r\nJWT_SECRET=old\r\nPORT=9108\r\n")

	if err := persistEnvValue(".env", "JWT_SECRET", "new-secret"); err != nil {
		t.Fatalf("persist: %v", err)
	}
	got := readEnv(t)
	if got != "# head\r\nJWT_SECRET=new-secret\r\nPORT=9108\r\n" {
		t.Errorf("unexpected file content: %q", got)
	}

	if err := persistEnvValue(".env", "NEW_KEY", "v"); err != nil {
		t.Fatalf("persist new key: %v", err)
	}
	if got = readEnv(t); got != "# head\r\nJWT_SECRET=new-secret\r\nPORT=9108\r\n\r\nNEW_KEY=v\r\n" {
		t.Errorf("unexpected file content after append: %q", got)
	}
}

// TestEnvWriteIsAtomic 写入失败时不能留下半截文件或临时文件
func TestEnvWriteIsAtomic(t *testing.T) {
	withEnvFile(t, "PORT=9108\n")
	if err := writeEnvFile(".env", []byte("A=1\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := os.Stat(".env.tmp"); !os.IsNotExist(err) {
		t.Errorf("temporary file left behind")
	}
	if readEnv(t) != "A=1\n" {
		t.Errorf("unexpected content: %q", readEnv(t))
	}
}
