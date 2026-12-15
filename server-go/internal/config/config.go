package config

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const defaultJWTSecret = "YOUR_JWT_SECRET_HERE"

// DatabaseConfig 数据库连接配置，安装向导 Step 2 提交
type DatabaseConfig struct {
	Driver string
	Host   string
	Port   int
	User   string
	Pass   string
	Name   string
}

type Config struct {
	Port      int
	JWTSecret string

	DBDriver string
	DBHost   string
	DBPort   int
	DBUser   string
	DBPass   string
	DBName   string

	// DBSSLMode PostgreSQL 连接的 SSL 模式（DB_SSLMODE，默认 disable；
	// 托管数据库通常要求 require 或 verify-full），MySQL 不使用
	DBSSLMode string

	// DBConfigured 表示环境变量或 .env 中是否显式配置了数据库连接
	DBConfigured bool

	UploadDir string

	// MaxUploadBytes 单次上传请求体最大字节数（MAX_UPLOAD_BYTES，默认 200MB）
	MaxUploadBytes int64

	// CORSOrigins 允许跨域的来源列表（CORS_ORIGINS，逗号分隔）
	// 设为 * 表示放行全部来源（不推荐）；未配置时默认仅放行本地开发端口
	CORSOrigins []string

	// FilesRequireAuth 开启后 /api/files/* 需要有效令牌且校验归属（FILES_REQUIRE_AUTH）
	// 默认关闭以兼容外链分享场景；需要严格隐私时开启
	FilesRequireAuth bool

	// KeepImageMetadata 保留图片内的拍摄时间、设备、位置等元数据（KEEP_IMAGE_METADATA）
	// 默认移除，避免随外链泄露位置等信息；仅对 JPEG、PNG 生效且不重新编码像素
	KeepImageMetadata bool

	// FrontendDir 前端静态文件目录（前后端不分离部署），为空时后端不托管前端
	FrontendDir string

	// AllowReinstall 允许在安装锁文件存在时重新开放安装向导（ALLOW_REINSTALL）
	// 仅在确实需要重装（例如更换为空库）时临时开启
	AllowReinstall bool

	TrustProxy bool
}

// HasDatabaseConfig 检查数据库连接是否已显式配置（而非使用默认值）
func HasDatabaseConfig() bool {
	return os.Getenv("DB_USER") != "" || os.Getenv("DB_HOST") != "" || os.Getenv("DB_NAME") != ""
}

// SaveDatabaseConfig 将数据库配置写入 .env 文件
// 文件中原有的注释、空行和其他配置行（如 JWT_SECRET、PORT）保持不变，仅替换 DB_* 各项
func SaveDatabaseConfig(dbcfg DatabaseConfig) error {
	dbKeys := map[string]string{
		"DB_DRIVER":   dbcfg.Driver,
		"DB_HOST":     dbcfg.Host,
		"DB_PORT":     strconv.Itoa(dbcfg.Port),
		"DB_USER":     dbcfg.User,
		"DB_PASSWORD": dbcfg.Pass,
		"DB_NAME":     dbcfg.Name,
	}
	dbOrder := []string{"DB_DRIVER", "DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME"}

	for _, k := range dbOrder {
		encoded, err := encodeEnvValue(dbKeys[k])
		if err != nil {
			return fmt.Errorf("%s: %w", k, err)
		}
		dbKeys[k] = encoded
	}

	data, err := os.ReadFile(".env")
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	// 统一换行符处理，原文件为 CRLF 时在末尾还原
	text := strings.ReplaceAll(string(data), "\r\n", "\n")

	var out []string
	wroteDB := false
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		// 注释与空行原样保留
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			out = append(out, line)
			continue
		}
		key, _, ok := strings.Cut(strings.TrimPrefix(trimmed, "export "), "=")
		_, isDB := dbKeys[strings.TrimSpace(key)]
		if !ok || !isDB {
			out = append(out, line)
			continue
		}
		// 原有的 DB_* 配置：在第一次出现的位置写入新的数据库配置块，其余旧行删除
		if !wroteDB {
			wroteDB = true
			out = append(out, "# Database (written by installer)")
			for _, k := range dbOrder {
				out = append(out, k+"="+dbKeys[k])
			}
		}
	}
	if !wroteDB {
		if n := len(out); n > 0 && strings.TrimSpace(out[n-1]) != "" {
			out = append(out, "")
		}
		out = append(out, "# Database (written by installer)")
		for _, k := range dbOrder {
			out = append(out, k+"="+dbKeys[k])
		}
	}
	// 结尾保留一个换行
	result := strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n"
	if strings.Contains(string(data), "\r\n") {
		result = strings.ReplaceAll(result, "\n", "\r\n")
	}

	// 进程环境使用未编码的原值；文件内容已被编码，需还原
	for _, k := range dbOrder {
		_ = os.Setenv(k, decodeEnvValue(dbKeys[k]))
	}
	return writeEnvFile(".env", []byte(result))
}

func Load() (Config, error) {
	_ = loadDotEnvIfExists(".env")

	port := getInt("PORT", 9108)
	dbPort := getInt("DB_PORT", 3306)
	uploadDir, err := filepath.Abs(getString("UPLOAD_DIR", "uploads"))
	if err != nil {
		return Config{}, err
	}
	frontendDir := ""
	if v := strings.TrimSpace(os.Getenv("FRONTEND_DIR")); v != "" {
		frontendDir, err = filepath.Abs(v)
		if err != nil {
			return Config{}, err
		}
	}
	jwtSecret, err := resolveJWTSecret()
	if err != nil {
		return Config{}, err
	}
	trustProxy := getBool("TRUST_PROXY", false)
	dbDriver := strings.ToLower(getString("DB_DRIVER", "mysql"))
	dbName := getString("DB_NAME", "hmimg_db")
	dbConfigured := HasDatabaseConfig()
	// SQLite 是单文件数据库，没有主机/账号：只设 DB_DRIVER=sqlite 即视为已配置，
	// DB_NAME 当作文件路径使用，未指定时默认 data/hmimg.db
	if dbDriver == "sqlite" || dbDriver == "sqlite3" {
		if strings.TrimSpace(os.Getenv("DB_NAME")) == "" {
			dbName = filepath.Join("data", "hmimg.db")
		}
		dbConfigured = true
	}
	return Config{
		Port:              port,
		JWTSecret:         jwtSecret,
		DBDriver:          dbDriver,
		DBHost:            getString("DB_HOST", "127.0.0.1"),
		DBPort:            dbPort,
		DBUser:            getString("DB_USER", "hmimg"),
		DBPass:            getString("DB_PASSWORD", "hmimg_password"),
		DBName:            dbName,
		DBSSLMode:         strings.TrimSpace(os.Getenv("DB_SSLMODE")),
		DBConfigured:      dbConfigured,
		UploadDir:         uploadDir,
		MaxUploadBytes:    getInt64("MAX_UPLOAD_BYTES", 200<<20),
		CORSOrigins:       getCORSOrigins(),
		FilesRequireAuth:  getBool("FILES_REQUIRE_AUTH", false),
		KeepImageMetadata: getBool("KEEP_IMAGE_METADATA", false),
		FrontendDir:       frontendDir,
		AllowReinstall:    getBool("ALLOW_REINSTALL", false),
		TrustProxy:        trustProxy,
	}, nil
}

// defaultCORSOrigins 本地开发默认跨域来源（前端 dev server 端口）
var defaultCORSOrigins = []string{
	"http://localhost:9109",
	"http://127.0.0.1:9109",
}

// getCORSOrigins 解析 CORS_ORIGINS（逗号分隔的来源列表）
// 未配置时返回本地开发默认值；配置 * 表示放行全部来源
func getCORSOrigins() []string {
	raw := strings.TrimSpace(os.Getenv("CORS_ORIGINS"))
	if raw == "" {
		return defaultCORSOrigins
	}
	if raw == "*" {
		return []string{"*"}
	}
	out := make([]string, 0, 4)
	for _, part := range strings.Split(raw, ",") {
		if v := strings.TrimSpace(part); v != "" {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return defaultCORSOrigins
	}
	return out
}

func resolveJWTSecret() (string, error) {
	envSecret := strings.TrimSpace(os.Getenv("JWT_SECRET"))

	// 环境变量已显式配置且足够强：直接使用
	if envSecret != "" && envSecret != defaultJWTSecret && len(envSecret) >= 16 {
		return envSecret, nil
	}

	// 显式配置了过短的密钥（非占位符）视为错误配置，release 模式下拒绝启动
	if envSecret != "" && envSecret != defaultJWTSecret && len(envSecret) < 16 {
		if os.Getenv("GIN_MODE") == "release" {
			return "", errors.New("JWT_SECRET is too short (>= 16 chars required) in release mode")
		}
		log.Printf("WARNING: JWT_SECRET is too short; generating a strong secret instead")
		envSecret = ""
	}

	// 环境变量缺省或为占位符时，优先使用 .env 中已持久化的密钥
	if envSecret == "" || envSecret == defaultJWTSecret {
		if fileSecret := readEnvFileValue(".env", "JWT_SECRET"); fileSecret != "" && fileSecret != defaultJWTSecret && len(fileSecret) >= 16 {
			return fileSecret, nil
		}
	}

	// 首次运行：生成强随机密钥并写回 .env，重启后保持稳定
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	generated := hex.EncodeToString(buf)
	if err := persistEnvValue(".env", "JWT_SECRET", generated); err != nil {
		// 写入失败不阻断启动：仅本次进程内生效，重启后重新生成
		log.Printf("WARNING: failed to persist generated JWT_SECRET to .env (%v); it will change on restart", err)
	} else {
		log.Println("NOTICE: JWT_SECRET not configured; generated a strong secret and saved it to .env")
	}
	_ = os.Setenv("JWT_SECRET", generated)
	return generated, nil
}

// readEnvFileValue 从 .env 风格文件中读取指定键的值（不修改进程环境）
func readEnvFileValue(filePath, key string) string {
	f, err := os.Open(filePath)
	if err != nil {
		return ""
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != key {
			continue
		}
		v = decodeEnvValue(v)
		return v
	}
	return ""
}

// encodeEnvValue 把值编码为 .env 行中等号右侧的文本。
// 读取时会去掉首尾空白并剥掉成对引号，所以这类值必须用双引号包裹并转义，才能在重启后原样读回
func encodeEnvValue(v string) (string, error) {
	if strings.ContainsAny(v, "\r\n") {
		return "", errors.New("value must not contain line breaks")
	}
	if v == strings.TrimSpace(v) && !strings.HasPrefix(v, `"`) && !strings.HasPrefix(v, "'") {
		return v, nil
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`, nil
}

// decodeEnvValue 解析 .env 行中等号右侧的文本，是 encodeEnvValue 的逆操作；
// 不带双引号的旧写法保持原有处理方式（去首尾空白、剥成对的单引号）
func decodeEnvValue(v string) string {
	if strings.HasPrefix(v, `"`) {
		body := v[1:]
		var sb strings.Builder
		for i := 0; i < len(body); i++ {
			if body[i] == '\\' && i+1 < len(body) {
				i++
				sb.WriteByte(body[i])
				continue
			}
			if body[i] == '"' {
				break
			}
			sb.WriteByte(body[i])
		}
		return sb.String()
	}
	v = strings.TrimSpace(v)
	if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
		return v[1 : len(v)-1]
	}
	return v
}

// writeEnvFile 原子写入 .env：先写同目录临时文件再替换，避免写入中途失败留下被截断的配置
func writeEnvFile(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// persistEnvValue 将键值写入 .env 文件：已有则原位替换，没有则追加
func persistEnvValue(filePath, key, value string) error {
	encoded, err := encodeEnvValue(value)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(filePath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	// 统一换行符处理，原文件为 CRLF 时写回 CRLF
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	lines := []string{}
	if err == nil {
		lines = strings.Split(strings.TrimRight(text, "\n"), "\n")
	}

	replaced := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "export ") {
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "export "))
		}
		k, _, ok := strings.Cut(trimmed, "=")
		if ok && strings.TrimSpace(k) == key {
			lines[i] = key + "=" + encoded
			replaced = true
			break
		}
	}
	if !replaced {
		if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
			lines = append(lines, "")
		}
		lines = append(lines, key+"="+encoded)
	}

	out := strings.Join(lines, "\n") + "\n"
	if strings.Contains(string(raw), "\r\n") {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	return writeEnvFile(filePath, []byte(out))
}

func getBool(key string, def bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if v == "" {
		return def
	}
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return def
}

func getString(key, def string) string {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	return v
}

func getInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	parsed, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return parsed
}

// getInt64 读取整型环境变量（64 位），缺省或非法时返回默认值
func getInt64(key string, def int64) int64 {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	parsed, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return def
	}
	return parsed
}

func loadDotEnvIfExists(filePath string) error {
	f, err := os.Open(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		val = decodeEnvValue(val)
		if os.Getenv(key) == "" {
			_ = os.Setenv(key, val)
		}
	}
	return scanner.Err()
}
