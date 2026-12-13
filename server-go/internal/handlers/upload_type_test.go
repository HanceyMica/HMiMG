package handlers

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// buildUploadRequest 构造携带一个文件的 multipart 上传请求；contentType 为请求方声明的类型
func buildUploadRequest(t *testing.T, filename, contentType string, content []byte) *http.Request {
	t.Helper()
	body := &bytes.Buffer{}
	w := multipart.NewWriter(body)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="images"; filename="`+filename+`"`)
	h.Set("Content-Type", contentType)
	part, err := w.CreatePart(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	w.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/upload", body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	if err := req.ParseMultipartForm(32 << 20); err != nil {
		t.Fatal(err)
	}
	return req
}

// pngBytes 生成一张最小合法 PNG
func pngBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.White)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// 安全回归：把 HTML 伪装成 image/png 上传，必须按文件内容被拒绝
func TestDetectImageTypeRejectsSpoofedContentType(t *testing.T) {
	req := buildUploadRequest(t, "evil.html", "image/png",
		[]byte("<html><body><script>alert(document.cookie)</script></body></html>"))
	fh := req.MultipartForm.File["images"][0]

	if _, _, ok := detectImageType(fh); ok {
		t.Fatal("HTML content with a spoofed image/png Content-Type must be rejected")
	}
}

// 安全回归：真实的 HTML 文件头，即使扩展名伪装成图片也要拒绝
func TestDetectImageTypeRejectsHtmlNamedAsImage(t *testing.T) {
	req := buildUploadRequest(t, "photo.png", "image/png",
		[]byte("<!DOCTYPE html><html><body>x</body></html>"))
	fh := req.MultipartForm.File["images"][0]

	if _, _, ok := detectImageType(fh); ok {
		t.Fatal("HTML content named photo.png must be rejected")
	}
}

func TestDetectImageTypeAcceptsRealImages(t *testing.T) {
	req := buildUploadRequest(t, "photo.txt", "text/plain", pngBytes(t))
	fh := req.MultipartForm.File["images"][0]

	mimeType, ext, ok := detectImageType(fh)
	if !ok {
		t.Fatal("a real PNG must be accepted regardless of the declared type or name")
	}
	if mimeType != "image/png" || ext != ".png" {
		t.Fatalf("expect image/png with .png, got %q %q", mimeType, ext)
	}
}

// 存储文件名的扩展名必须来自白名单映射，不能沿用上传时的原始扩展名
func TestUniqueFilenameUsesServerSideExtension(t *testing.T) {
	dir := t.TempDir()
	name := uniqueFilename(dir, ".png")
	if !strings.HasSuffix(name, ".png") {
		t.Fatalf("stored filename should end with the server-side extension, got %q", name)
	}
	if strings.Contains(name, ".html") {
		t.Fatalf("stored filename must not carry a client-controlled extension, got %q", name)
	}
	if uniqueFilename(dir, ".png") == name {
		t.Fatal("filenames must not collide within the same millisecond")
	}
}

// 下载接口必须按白名单指定响应类型：历史遗留的 .html 文件只能作为二进制流返回，且禁止浏览器嗅探
func TestGetUploadedFileForcesSafeContentType(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "legacy.html"), []byte("<html><script>alert(1)</script>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "photo.png"), pngBytes(t), 0o600); err != nil {
		t.Fatal(err)
	}
	h := StorageHandler{UploadDir: dir}
	r := gin.New()
	r.GET("/api/files/*path", h.GetUploadedFile)

	do := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/files/"+path, nil))
		return w
	}

	bad := do("legacy.html")
	if bad.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", bad.Code)
	}
	if ct := bad.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Fatalf("legacy .html must be served as octet-stream, got %q", ct)
	}
	if bad.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("X-Content-Type-Options: nosniff is required on file responses")
	}

	good := do("photo.png")
	if ct := good.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("png must be served as image/png, got %q", ct)
	}

	// 上传目录内的锁文件等隐藏文件不可经文件接口读取
	if w := do(".installed.lock"); w.Code != http.StatusBadRequest {
		t.Fatalf("hidden files must be rejected, got %d", w.Code)
	}
}

// 下载时的响应类型只认白名单扩展名，其余一律按二进制流返回
func TestImageContentTypesWhitelist(t *testing.T) {
	for _, ext := range []string{".html", ".htm", ".svg", ".js", ".txt", ""} {
		if _, ok := imageContentTypes[ext]; ok {
			t.Fatalf("extension %q must not be served with an executable or caller-chosen type", ext)
		}
	}
	for _, ext := range []string{".jpg", ".jpeg", ".png", ".gif", ".webp"} {
		if _, ok := imageContentTypes[ext]; !ok {
			t.Fatalf("image extension %q should be in the whitelist", ext)
		}
	}
}
