package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hmimg-server-go/internal/config"

	"github.com/gin-gonic/gin"
)

// newStaticRouter 构建一个托管临时前端目录的路由，目录结构模拟 Vite 构建产物
func newStaticRouter(t *testing.T, withIndex bool) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "app-abc123.js"), []byte("console.log(1)"), 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}
	if withIndex {
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>app</html>"), 0o644); err != nil {
			t.Fatalf("write index: %v", err)
		}
	}
	return NewRouter(config.Config{
		JWTSecret:   "test-secret-at-least-32-bytes!!",
		UploadDir:   t.TempDir(),
		CORSOrigins: []string{"http://localhost:5173"},
		FrontendDir: dir,
	})
}

func get(t *testing.T, r *gin.Engine, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

// TestStaticServesSpa 单服务模式：根路径与前端路由都返回 index.html，且入口页不缓存
func TestStaticServesSpa(t *testing.T) {
	r := newStaticRouter(t, true)
	for _, path := range []string{"/", "/install", "/album/5", "/images/logo.png"} {
		w := get(t, r, path)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<html>app</html>") {
			t.Errorf("GET %s: got %d %q, want index.html", path, w.Code, w.Body.String())
		}
		if got := w.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("GET %s: Cache-Control = %q, want no-cache", path, got)
		}
	}
}

// TestStaticHashedAssetsAreCached 带哈希的资源文件原样返回并允许长期缓存
func TestStaticHashedAssetsAreCached(t *testing.T) {
	w := get(t, newStaticRouter(t, true), "/assets/app-abc123.js")
	if w.Code != http.StatusOK || w.Body.String() != "console.log(1)" {
		t.Fatalf("asset: %d %q", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("Cache-Control = %q", got)
	}
	if got := w.Header().Get("Content-Type"); !strings.Contains(got, "javascript") {
		t.Errorf("Content-Type = %q, want javascript", got)
	}
}

// TestStaticNeverOverridesApi 未命中的 /api 路径返回 JSON 404，不能被前端的 index.html 接管
func TestStaticNeverOverridesApi(t *testing.T) {
	w := get(t, newStaticRouter(t, true), "/api/does-not-exist")
	if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "<html>") {
		t.Fatalf("api fallback: %d %q", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); !strings.Contains(got, "application/json") {
		t.Errorf("Content-Type = %q, want JSON", got)
	}
}

// TestStaticRejectsPathTraversal 前端目录之外的系统文件不可读取
func TestStaticRejectsPathTraversal(t *testing.T) {
	r := newStaticRouter(t, true)
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("top-secret"), 0o644); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	target := "/..%2f..%2f" + filepath.ToSlash(strings.TrimPrefix(secret, filepath.VolumeName(secret)))
	w := get(t, r, target)
	// 未命中文件时回退 index.html 属于预期；关键是不能读出目录外的文件内容
	if strings.Contains(w.Body.String(), "top-secret") {
		t.Fatalf("path traversal read a file outside the frontend dir: %q", w.Body.String())
	}
	if w.Code != http.StatusOK && w.Code != http.StatusNotFound && w.Code != http.StatusBadRequest {
		t.Fatalf("unexpected status %d", w.Code)
	}
}

// TestStaticWithoutIndexFallsBackToPlainText 前端目录没有 index.html 时按无前端处理
func TestStaticWithoutIndexFallsBackToPlainText(t *testing.T) {
	w := get(t, newStaticRouter(t, false), "/")
	if w.Code != http.StatusOK || w.Body.String() != "HMiMG API Server" {
		t.Fatalf("root without frontend: %d %q", w.Code, w.Body.String())
	}
}
