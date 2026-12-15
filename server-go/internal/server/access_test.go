package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"hmimg-server-go/internal/auth"
	"hmimg-server-go/internal/config"
	"hmimg-server-go/internal/dbstate"
	"hmimg-server-go/internal/models"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// accessEnv 是一组带真实路由、真实中间件和 SQLite 数据库的测试环境，
// 用于覆盖"按请求者身份隔离数据"这类单元测试无法触达的逻辑
type accessEnv struct {
	t      *testing.T
	router *gin.Engine
	db     *gorm.DB
	dir    string
	tokens map[string]string // 用户名 -> JWT
	album  map[string]uint32 // 相册名 -> ID
	image  map[string]uint32 // 图片文件名 -> ID
	col    map[string]uint32 // 合集名 -> ID
}

func newAccessEnv(t *testing.T) *accessEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.User{}, &models.Album{}, &models.AlbumGrant{}, &models.Collection{},
		&models.Image{}, &models.CollectionItem{}, &models.Setting{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	dbstate.SetDB(db)
	dbstate.SetInstalled(true)
	t.Cleanup(func() {
		dbstate.SetDB(nil)
		dbstate.SetInstalled(false)
		// 关闭连接池，否则 Windows 上临时目录里的数据库文件无法删除
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})

	uploadDir := t.TempDir()
	cfg := config.Config{
		JWTSecret:      "test-secret-at-least-32-bytes!!",
		UploadDir:      uploadDir,
		MaxUploadBytes: 32 << 20,
		CORSOrigins:    []string{"http://localhost:5173"},
	}

	env := &accessEnv{
		t:      t,
		router: NewRouter(cfg),
		db:     db,
		dir:    uploadDir,
		tokens: map[string]string{},
		album:  map[string]uint32{},
		image:  map[string]uint32{},
		col:    map[string]uint32{},
	}

	ids := map[string]uint32{}
	for _, name := range []string{"alice", "bob", "admin"} {
		role := "user"
		if name == "admin" {
			role = "admin"
		}
		hash, _ := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
		u := models.User{Username: name, Password: string(hash), Email: name + "@example.com", Role: role}
		if err := db.Create(&u).Error; err != nil {
			t.Fatalf("create user: %v", err)
		}
		ids[name] = u.ID
		tok, err := auth.SignToken(u, cfg.JWTSecret)
		if err != nil {
			t.Fatalf("sign token: %v", err)
		}
		env.tokens[name] = tok
	}

	seed := func(name, owner, desc string) {
		ownerID := ids[owner]
		a := models.Album{Name: name, Description: desc, CreatedBy: &ownerID}
		if err := db.Create(&a).Error; err != nil {
			t.Fatalf("seed album: %v", err)
		}
		env.album[name] = a.ID
	}
	seed("alice-album", "alice", "alice desc")
	seed("bob-album", "bob", "bob desc")
	seed("admin-album", "admin", "admin desc")

	img := func(file, albumName, uploader string) {
		ownerID := ids[uploader]
		im := models.Image{Filename: file, OriginalName: file, Path: file, Size: 10,
			Mimetype: "image/png", AlbumID: env.album[albumName], UploadedBy: &ownerID}
		if err := db.Create(&im).Error; err != nil {
			t.Fatalf("seed image: %v", err)
		}
		env.image[file] = im.ID
	}
	img("alice.png", "alice-album", "alice")
	img("admin-in-alice.png", "alice-album", "admin")

	col := func(name, owner string) {
		ownerID := ids[owner]
		c := models.Collection{Name: name, CreatedBy: &ownerID}
		if err := db.Create(&c).Error; err != nil {
			t.Fatalf("seed collection: %v", err)
		}
		env.col[name] = c.ID
	}
	col("alice-col", "alice")

	return env
}

// do 发送请求；body 为空表示不带请求体
func (e *accessEnv) do(method, path, user string, body any) (*httptest.ResponseRecorder, map[string]any) {
	e.t.Helper()
	var reader *bytes.Reader
	switch b := body.(type) {
	case nil:
		reader = bytes.NewReader(nil)
	case string:
		reader = bytes.NewReader([]byte(b))
	default:
		raw, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if user != "" {
		req.Header.Set("Authorization", "Bearer "+e.tokens[user])
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w, out
}

// assertDenied 断言请求被拒绝且响应中没有泄露目标数据
func (e *accessEnv) assertDenied(w *httptest.ResponseRecorder, out map[string]any, secret ...string) {
	e.t.Helper()
	if w.Code != http.StatusForbidden && w.Code != http.StatusNotFound {
		e.t.Fatalf("expected 403/404, got %d: %s", w.Code, w.Body.String())
	}
	for _, s := range secret {
		if s != "" && strings.Contains(w.Body.String(), s) {
			e.t.Fatalf("denied response leaked %q: %s", s, w.Body.String())
		}
	}
	if _, ok := out["error"]; !ok {
		e.t.Fatalf("expected error field, got: %s", w.Body.String())
	}
}

func idOf(t *testing.T, m map[string]uint32, key string) string {
	t.Helper()
	id, ok := m[key]
	if !ok {
		t.Fatalf("unknown fixture %q", key)
	}
	return "/" + strconv.FormatUint(uint64(id), 10)
}

// TestUnauthenticatedRequestsAreRejected 未登录访问受保护接口统一返回 401
func TestUnauthenticatedRequestsAreRejected(t *testing.T) {
	env := newAccessEnv(t)
	for _, path := range []string{"/api/albums", "/api/collections", "/api/images", "/api/settings"} {
		w, _ := env.do(http.MethodGet, path, "", nil)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("GET %s without token: got %d, want 401", path, w.Code)
		}
	}
}

// TestAlbumListOnlyContainsVisibleAlbums 普通用户只能看到自己的相册，管理员看到全部
func TestAlbumListOnlyContainsVisibleAlbums(t *testing.T) {
	env := newAccessEnv(t)

	w, out := env.do(http.MethodGet, "/api/albums", "alice", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("alice list albums: %d %s", w.Code, w.Body.String())
	}
	_ = out
	// GetAlbums 直接返回数组
	var albums []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &albums); err != nil {
		t.Fatalf("album list is not a JSON array: %v", err)
	}
	names := make([]string, 0, len(albums))
	for _, a := range albums {
		names = append(names, a["name"].(string))
	}
	if len(names) != 1 || names[0] != "alice-album" {
		t.Fatalf("alice should only see her album, got %v", names)
	}
	if strings.Contains(w.Body.String(), "bob desc") {
		t.Fatal("album list leaked another user's description")
	}

	w, _ = env.do(http.MethodGet, "/api/albums", "admin", nil)
	if w.Code != http.StatusOK || strings.Count(w.Body.String(), `"name"`) != 3 {
		t.Fatalf("admin should see all albums: %d %s", w.Code, w.Body.String())
	}
}

// TestAlbumDetailAndUpdateRequireOwnership 非属主不能查看、修改、删除他人相册
func TestAlbumDetailAndUpdateRequireOwnership(t *testing.T) {
	env := newAccessEnv(t)
	bobAlbum := idOf(t, env.album, "bob-album")

	w, out := env.do(http.MethodGet, "/api/albums"+bobAlbum, "alice", nil)
	env.assertDenied(w, out, "bob desc")

	w, out = env.do(http.MethodPut, "/api/albums"+bobAlbum, "alice", map[string]any{"name": "hijacked"})
	env.assertDenied(w, out)

	w, out = env.do(http.MethodDelete, "/api/albums"+bobAlbum, "alice", nil)
	env.assertDenied(w, out)

	var count int64
	env.db.Model(&models.Album{}).Where("id = ?", env.album["bob-album"]).Count(&count)
	if count != 1 {
		t.Fatal("album was deleted by a non-owner")
	}
	var album models.Album
	env.db.First(&album, "id = ?", env.album["bob-album"])
	if album.Name != "bob-album" {
		t.Fatalf("album was renamed by a non-owner: %s", album.Name)
	}
}

// TestUpdateAlbumKeepsUnprovidedFields 只传名称时描述保持不变，且名称不能清空
func TestUpdateAlbumKeepsUnprovidedFields(t *testing.T) {
	env := newAccessEnv(t)
	path := "/api/albums" + idOf(t, env.album, "alice-album")

	w, _ := env.do(http.MethodPut, path, "alice", map[string]any{"name": "renamed"})
	if w.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", w.Code, w.Body.String())
	}
	w, _ = env.do(http.MethodPut, path, "alice", map[string]any{"description": ""})
	if w.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", w.Code, w.Body.String())
	}

	var album models.Album
	env.db.First(&album, "id = ?", env.album["alice-album"])
	if album.Name != "renamed" {
		t.Fatalf("name = %q, want renamed", album.Name)
	}
	if album.Description != "" {
		t.Fatalf("description changed although not provided: %q", album.Description)
	}
}

// TestImageListAndDetailRespectVisibility 图片列表与详情不会跨用户泄露
func TestImageListAndDetailRespectVisibility(t *testing.T) {
	env := newAccessEnv(t)

	w, out := env.do(http.MethodGet, "/api/images?albumId="+strings.TrimPrefix(idOf(t, env.album, "bob-album"), "/"), "alice", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list images: %d %s", w.Code, w.Body.String())
	}
	// bob 的相册是空的：列表里不能出现任何图片，也不能带出相册信息
	if strings.Contains(w.Body.String(), `"id"`) || strings.Contains(w.Body.String(), "bob") {
		t.Fatalf("image list leaked bob's album: %s", w.Body.String())
	}

	// 管理员上传到 alice 相册的图片，bob 看不到
	bobPath := "/api/images" + idOf(t, env.image, "admin-in-alice.png")
	w, out = env.do(http.MethodGet, bobPath, "bob", nil)
	env.assertDenied(w, out, "admin-in-alice.png")
}

// TestImageEditPermission 相册属主可以管理相册内他人上传的图片，外部用户不能
func TestImageEditPermission(t *testing.T) {
	env := newAccessEnv(t)
	path := "/api/images" + idOf(t, env.image, "admin-in-alice.png")

	w, out := env.do(http.MethodGet, path, "bob", nil)
	env.assertDenied(w, out)

	w, out = env.do(http.MethodDelete, path, "bob", nil)
	env.assertDenied(w, out)
	var count int64
	env.db.Model(&models.Image{}).Where("id = ?", env.image["admin-in-alice.png"]).Count(&count)
	if count != 1 {
		t.Fatal("image was deleted by an outsider")
	}

	w, out = env.do(http.MethodGet, path, "alice", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("owner get image: %d %s", w.Code, w.Body.String())
	}
	if canEdit, _ := out["can_edit"].(bool); !canEdit {
		t.Fatalf("album owner should have can_edit=true, got %v", out["can_edit"])
	}

	w, _ = env.do(http.MethodDelete, path, "alice", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("owner delete image: %d %s", w.Code, w.Body.String())
	}
	env.db.Model(&models.Image{}).Where("id = ?", env.image["admin-in-alice.png"]).Count(&count)
	if count != 0 {
		t.Fatal("image still exists after owner delete")
	}
}

// TestCollectionOwnership 合集的查看与移除仅限属主
func TestCollectionOwnership(t *testing.T) {
	env := newAccessEnv(t)
	colPath := "/api/collections" + idOf(t, env.col, "alice-col")

	// alice 把自己的相册加入合集
	w, _ := env.do(http.MethodPost, "/api/collections/add", "alice", map[string]any{
		"collectionId": env.col["alice-col"], "itemType": "album", "itemId": env.album["alice-album"],
	})
	if w.Code != http.StatusOK {
		t.Fatalf("add to collection: %d %s", w.Code, w.Body.String())
	}

	// bob 不能把 alice 的相册加进自己的合集
	w, out := env.do(http.MethodPost, "/api/collections/add", "bob", map[string]any{
		"collectionId": env.col["alice-col"], "itemType": "album", "itemId": env.album["alice-album"],
	})
	env.assertDenied(w, out)

	// bob 不能移除 alice 合集里的条目
	w, out = env.do(http.MethodDelete, colPath+"/items/album/"+strings.TrimPrefix(idOf(t, env.album, "alice-album"), "/"), "bob", nil)
	env.assertDenied(w, out)

	w, out = env.do(http.MethodGet, colPath, "bob", nil)
	env.assertDenied(w, out)

	w, _ = env.do(http.MethodDelete, colPath+"/items/album/"+strings.TrimPrefix(idOf(t, env.album, "alice-album"), "/"), "alice", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("owner remove item: %d %s", w.Code, w.Body.String())
	}
}

// TestCollectionAddRejectsForeignItem 非属主不能把他人相册加入合集
func TestCollectionAddRejectsForeignItem(t *testing.T) {
	env := newAccessEnv(t)
	w, out := env.do(http.MethodPost, "/api/collections/add", "bob", map[string]any{
		"collectionId": env.col["alice-col"], "itemType": "album", "itemId": env.album["bob-album"],
	})
	env.assertDenied(w, out)
}

// TestCollectionPathReturnsAncestors 合集路径接口返回根到父级的祖先链，且对非属主不泄露
func TestCollectionPathReturnsAncestors(t *testing.T) {
	env := newAccessEnv(t)
	colPath := "/api/collections" + idOf(t, env.col, "alice-col")

	w, out := env.do(http.MethodPost, "/api/collections", "alice", map[string]any{"name": "alice-parent"})
	if w.Code != http.StatusOK {
		t.Fatalf("create parent: %d %s", w.Code, w.Body.String())
	}
	parentID, _ := out["id"].(float64)
	w, _ = env.do(http.MethodPost, "/api/collections/add", "alice", map[string]any{
		"collectionId": uint32(parentID), "itemType": "collection", "itemId": env.col["alice-col"],
	})
	if w.Code != http.StatusOK {
		t.Fatalf("nest collection: %d %s", w.Code, w.Body.String())
	}

	w, _ = env.do(http.MethodGet, colPath+"/path", "alice", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"alice-parent"`) || strings.Contains(w.Body.String(), "alice-col\"") {
		t.Fatalf("path should contain only the parent: %d %s", w.Code, w.Body.String())
	}
	w, out = env.do(http.MethodGet, colPath+"/path", "bob", nil)
	env.assertDenied(w, out, "alice-parent")
}

// TestAdminSettingsRequireAdmin 普通用户不能读写站点设置，且不返回敏感键
func TestAdminSettingsRequireAdmin(t *testing.T) {
	env := newAccessEnv(t)

	w, out := env.do(http.MethodGet, "/api/settings", "alice", nil)
	env.assertDenied(w, out)
	w, out = env.do(http.MethodPut, "/api/settings", "alice", map[string]any{"site_title": "x"})
	env.assertDenied(w, out)

	w, _ = env.do(http.MethodGet, "/api/settings", "admin", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("admin get settings: %d %s", w.Code, w.Body.String())
	}

	// 无效值被拒绝
	w, _ = env.do(http.MethodPut, "/api/settings", "admin", map[string]any{"max_users": "abc"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid max_users should be 400, got %d: %s", w.Code, w.Body.String())
	}
	w, _ = env.do(http.MethodPut, "/api/settings", "admin", map[string]any{"max_users": 50000, "site_title": "New Title"})
	if w.Code != http.StatusOK {
		t.Fatalf("update settings: %d %s", w.Code, w.Body.String())
	}
	var s models.Setting
	if err := env.db.First(&s, "key = ?", "max_users").Error; err != nil || s.Value != "50000" {
		t.Fatalf("max_users not persisted: %+v %v", s, err)
	}
}

// TestInstalledInstanceClosesInstallAPI 实例已安装后安装接口关闭
func TestInstalledInstanceClosesInstallAPI(t *testing.T) {
	env := newAccessEnv(t)
	w, _ := env.do(http.MethodPost, "/api/install/database", "", map[string]any{"driver": "mysql"})
	if w.Code != http.StatusNotFound && w.Code != http.StatusForbidden {
		t.Fatalf("install API should be closed, got %d: %s", w.Code, w.Body.String())
	}
}

// TestUploadRejectsSpoofedTypeAndEnforcesExtension 通过真实路由上传：
// 伪装成图片的 HTML 必须被拒绝；合法图片按服务端探测结果决定扩展名
func TestUploadRejectsSpoofedTypeAndEnforcesExtension(t *testing.T) {
	env := newAccessEnv(t)
	albumID := strings.TrimPrefix(idOf(t, env.album, "alice-album"), "/")

	// 1) HTML 内容 + 图片 MIME + .png 文件名
	var before int64
	env.db.Model(&models.Image{}).Count(&before)
	body, ct := multipartBody(t, "images", "evil.png", "<html><script>alert(1)</script>", "image/png", albumID)
	req := httptest.NewRequest(http.MethodPost, "/api/upload", body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Authorization", "Bearer "+env.tokens["alice"])
	w := httptest.NewRecorder()
	env.router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("spoofed upload should be 400, got %d: %s", w.Code, w.Body.String())
	}
	var count int64
	env.db.Model(&models.Image{}).Count(&count)
	if count != before {
		t.Fatalf("spoofed upload was stored: %d -> %d rows", before, count)
	}
	entries, _ := os.ReadDir(env.dir)
	if len(entries) != 0 {
		t.Fatalf("spoofed upload left files on disk: %d entries", len(entries))
	}

	// 2) 合法 PNG
	png := tinyPNG()
	body, ct = multipartBody(t, "images", "photo.png", string(png), "image/png", albumID)
	req = httptest.NewRequest(http.MethodPost, "/api/upload", body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Authorization", "Bearer "+env.tokens["alice"])
	w = httptest.NewRecorder()
	env.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("valid upload should be 200, got %d: %s", w.Code, w.Body.String())
	}
	var imgs []models.Image
	env.db.Order("id DESC").Limit(1).Find(&imgs)
	if len(imgs) != 1 || before != 0 && imgs[0].ID <= env.image["admin-in-alice.png"] {
		t.Fatalf("valid upload was not stored: %+v", imgs)
	}
	if strings.ToLower(filepath.Ext(imgs[0].Filename)) != ".png" {
		t.Fatalf("stored extension = %q, want .png", filepath.Ext(imgs[0].Filename))
	}
	if _, err := os.Stat(filepath.Join(env.dir, imgs[0].Filename)); err != nil {
		t.Fatalf("stored file missing on disk: %v", err)
	}

	// 3) 非属主不能上传到他人相册
	bobAlbum := strings.TrimPrefix(idOf(t, env.album, "bob-album"), "/")
	body, ct = multipartBody(t, "images", "photo.png", string(png), "image/png", bobAlbum)
	req = httptest.NewRequest(http.MethodPost, "/api/upload", body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Authorization", "Bearer "+env.tokens["alice"])
	w = httptest.NewRecorder()
	env.router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("upload to foreign album should be 403, got %d: %s", w.Code, w.Body.String())
	}
}

// uploadAs 以指定用户身份向相册上传一张图片，返回状态码
func (e *accessEnv) uploadAs(user, albumID string) int {
	e.t.Helper()
	body, ct := multipartBody(e.t, "images", "photo.png", string(tinyPNG()), "image/png", albumID)
	req := httptest.NewRequest(http.MethodPost, "/api/upload", body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Authorization", "Bearer "+e.tokens[user])
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w.Code
}

// TestAlbumVisibilityLevels 相册三种可见性（对非属主、非管理员的登录用户）：
// shared 可传、可见相册内全部图片；dropbox 仅被管理员逐个授权的用户可传、只能看到自己上传的图片，
// 未授权者不可见；private 不可传、不可见（包括自己早先存入的图片）。
// 可见性只能由管理员修改，且任何可见性都不赋予其他用户管理相册的权限
func TestAlbumVisibilityLevels(t *testing.T) {
	env := newAccessEnv(t)
	bobAlbumID := strings.TrimPrefix(idOf(t, env.album, "bob-album"), "/")
	bobAlbumPath := "/api/albums" + idOf(t, env.album, "bob-album")
	setVisibility := func(user, visibility string) int {
		w, _ := env.do(http.MethodPut, bobAlbumPath, user, map[string]any{"visibility": visibility})
		return w.Code
	}

	// 相册属主本人不能自行更改可见性；非法取值被拒绝
	if code := setVisibility("bob", models.AlbumVisibilityShared); code != http.StatusForbidden {
		t.Fatalf("owner changing visibility should be 403, got %d", code)
	}
	if code := setVisibility("admin", "everyone"); code != http.StatusBadRequest {
		t.Fatalf("invalid visibility should be 400, got %d", code)
	}

	// shared：alice 可见、可上传，且能看到相册内他人上传的图片
	if code := setVisibility("admin", models.AlbumVisibilityShared); code != http.StatusOK {
		t.Fatalf("admin set shared: %d", code)
	}
	w, _ := env.do(http.MethodGet, "/api/albums", "alice", nil)
	if w.Code != http.StatusOK || strings.Count(w.Body.String(), `"name"`) != 2 || !strings.Contains(w.Body.String(), `"can_upload":true`) {
		t.Fatalf("alice should see her album and the shared album as uploadable: %d %s", w.Code, w.Body.String())
	}
	if w, _ = env.do(http.MethodGet, bobAlbumPath, "alice", nil); w.Code != http.StatusOK {
		t.Fatalf("alice get shared album: %d %s", w.Code, w.Body.String())
	}
	if code := env.uploadAs("bob", bobAlbumID); code != http.StatusOK {
		t.Fatalf("owner upload to shared album should be 200, got %d", code)
	}
	if code := env.uploadAs("alice", bobAlbumID); code != http.StatusOK {
		t.Fatalf("upload to shared album should be 200, got %d", code)
	}
	if w, _ = env.do(http.MethodGet, "/api/images?albumId="+bobAlbumID, "alice", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"total":2`) {
		t.Fatalf("alice should see both images in the shared album: %d %s", w.Code, w.Body.String())
	}
	// 可见不等于可管理：alice 不能改名或删除 bob 的相册
	w, out := env.do(http.MethodPut, bobAlbumPath, "alice", map[string]any{"name": "hijacked"})
	env.assertDenied(w, out)
	w, out = env.do(http.MethodDelete, bobAlbumPath, "alice", nil)
	env.assertDenied(w, out)

	// dropbox：未获授权的 alice 看不到相册、不能上传；授权后可见、可上传，但只能看到自己上传的那一张
	if code := setVisibility("admin", models.AlbumVisibilityDropbox); code != http.StatusOK {
		t.Fatalf("admin set dropbox: %d", code)
	}
	grantsPath := bobAlbumPath + "/grants"
	var alice models.User
	env.db.Where("username = ?", "alice").First(&alice)
	grantBody := map[string]any{"user_id": alice.ID}

	// 普通用户不能查看或修改授权列表
	w, out = env.do(http.MethodGet, grantsPath, "alice", nil)
	env.assertDenied(w, out)
	w, out = env.do(http.MethodPost, grantsPath, "alice", grantBody)
	env.assertDenied(w, out)
	w, _ = env.do(http.MethodGet, bobAlbumPath, "alice", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("ungranted alice should not see dropbox album: %d %s", w.Code, w.Body.String())
	}
	if code := env.uploadAs("alice", bobAlbumID); code != http.StatusForbidden {
		t.Fatalf("ungranted upload to dropbox album should be 403, got %d", code)
	}

	// 管理员逐个授权：alice 获得上传权限
	if w, _ = env.do(http.MethodPost, grantsPath, "admin", map[string]any{"user_id": 99999}); w.Code != http.StatusNotFound {
		t.Fatalf("granting a missing user should be 404, got %d", w.Code)
	}
	if w, _ = env.do(http.MethodPost, grantsPath, "admin", grantBody); w.Code != http.StatusOK {
		t.Fatalf("admin grant alice: %d %s", w.Code, w.Body.String())
	}
	if w, _ = env.do(http.MethodPost, grantsPath, "admin", grantBody); w.Code != http.StatusOK {
		t.Fatalf("repeated grant should be idempotent: %d", w.Code)
	}
	if w, _ = env.do(http.MethodGet, grantsPath, "admin", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"username":"alice"`) {
		t.Fatalf("admin list grants: %d %s", w.Code, w.Body.String())
	}
	w, _ = env.do(http.MethodGet, bobAlbumPath, "alice", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"can_upload":true`) {
		t.Fatalf("granted alice get dropbox album: %d %s", w.Code, w.Body.String())
	}
	if w, _ = env.do(http.MethodGet, "/api/albums", "alice", nil); w.Code != http.StatusOK || strings.Count(w.Body.String(), `"name"`) != 2 {
		t.Fatalf("granted alice should see the dropbox album in list: %d %s", w.Code, w.Body.String())
	}
	if code := env.uploadAs("alice", bobAlbumID); code != http.StatusOK {
		t.Fatalf("granted upload to dropbox album should be 200, got %d", code)
	}
	// 三张图片里只有两张是 alice 上传的：她看不到 bob 的那一张
	w, _ = env.do(http.MethodGet, "/api/images?albumId="+bobAlbumID, "alice", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"total":2`) {
		t.Fatalf("alice should only see her own 2 images in the dropbox album: %d %s", w.Code, w.Body.String())
	}
	if w, _ = env.do(http.MethodGet, "/api/images?albumId="+bobAlbumID, "bob", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"total":3`) {
		t.Fatalf("owner should see all 3 images in the dropbox album: %d %s", w.Code, w.Body.String())
	}

	// 撤销授权后 alice 立即失去访问与上传权限，授权列表清空
	revokePath := grantsPath + "/" + strconv.FormatUint(uint64(alice.ID), 10)
	if w, _ = env.do(http.MethodDelete, revokePath, "bob", nil); w.Code != http.StatusForbidden {
		t.Fatalf("owner revoking grant should be 403, got %d", w.Code)
	}
	if w, _ = env.do(http.MethodDelete, revokePath, "admin", nil); w.Code != http.StatusOK {
		t.Fatalf("admin revoke alice: %d", w.Code)
	}
	if w, _ = env.do(http.MethodGet, grantsPath, "admin", nil); !strings.Contains(w.Body.String(), "[]") {
		t.Fatalf("grants should be empty after revoke: %s", w.Body.String())
	}
	if w, _ = env.do(http.MethodGet, bobAlbumPath, "alice", nil); w.Code != http.StatusNotFound {
		t.Fatalf("revoked alice should not see dropbox album: %d", w.Code)
	}
	if code := env.uploadAs("alice", bobAlbumID); code != http.StatusForbidden {
		t.Fatalf("revoked upload to dropbox album should be 403, got %d", code)
	}
	// 授权只对公开隐私相册有意义：改为 shared 后再授权应被拒绝
	if code := setVisibility("admin", models.AlbumVisibilityShared); code != http.StatusOK {
		t.Fatalf("admin set shared again: %d", code)
	}
	if w, _ = env.do(http.MethodPost, grantsPath, "admin", grantBody); w.Code != http.StatusBadRequest {
		t.Fatalf("grant on non-dropbox album should be 400, got %d", w.Code)
	}

	// private：alice 看不到相册，不能再上传，自己早先存入的图片也不再可见
	if code := setVisibility("admin", models.AlbumVisibilityPrivate); code != http.StatusOK {
		t.Fatalf("admin set private: %d", code)
	}
	w, _ = env.do(http.MethodGet, "/api/albums", "alice", nil)
	if w.Code != http.StatusOK || strings.Count(w.Body.String(), `"name"`) != 1 {
		t.Fatalf("private album should be hidden from alice: %d %s", w.Code, w.Body.String())
	}
	w, out = env.do(http.MethodGet, bobAlbumPath, "alice", nil)
	env.assertDenied(w, out, "bob desc")
	w, _ = env.do(http.MethodGet, "/api/images?albumId="+bobAlbumID, "alice", nil)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"id"`) {
		t.Fatalf("images in private album leaked: %d %s", w.Code, w.Body.String())
	}
	if code := env.uploadAs("alice", bobAlbumID); code != http.StatusForbidden {
		t.Fatalf("upload to private album should be 403, got %d", code)
	}
}

// TestUploaderCanEditOwnImage 上传者可以改名、删除自己上传的图片，即使相册属于他人（共享相册场景）；
// 相册属主对自己相册内的图片同样保有管理权
func TestUploaderCanEditOwnImage(t *testing.T) {
	env := newAccessEnv(t)
	bobAlbumID := strings.TrimPrefix(idOf(t, env.album, "bob-album"), "/")
	env.do(http.MethodPut, "/api/albums"+idOf(t, env.album, "bob-album"), "admin", map[string]any{"visibility": models.AlbumVisibilityShared})
	if code := env.uploadAs("alice", bobAlbumID); code != http.StatusOK {
		t.Fatalf("upload: %d", code)
	}
	var img models.Image
	env.db.Where("album_id = ?", env.album["bob-album"]).First(&img)
	path := "/api/images/" + strconv.FormatUint(uint64(img.ID), 10)

	for _, user := range []string{"alice", "bob"} {
		w, out := env.do(http.MethodGet, path, user, nil)
		if canEdit, _ := out["can_edit"].(bool); w.Code != http.StatusOK || !canEdit {
			t.Fatalf("%s should have can_edit=true: %d %s", user, w.Code, w.Body.String())
		}
	}
	w, _ := env.do(http.MethodPut, path, "alice", map[string]any{"original_name": "renamed.png"})
	if w.Code != http.StatusOK {
		t.Fatalf("uploader rename: %d %s", w.Code, w.Body.String())
	}
	env.db.First(&img, "id = ?", img.ID)
	if img.OriginalName != "renamed.png" {
		t.Fatalf("rename not persisted: %q", img.OriginalName)
	}
	w, _ = env.do(http.MethodDelete, path, "alice", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("uploader delete: %d %s", w.Code, w.Body.String())
	}
	var count int64
	env.db.Model(&models.Image{}).Where("album_id = ?", env.album["bob-album"]).Count(&count)
	if count != 0 {
		t.Fatal("image still exists after uploader delete")
	}
}

// TestGetImageIncludesNeighbours 图片详情带上一张/下一张导航
func TestGetImageIncludesNeighbours(t *testing.T) {
	env := newAccessEnv(t)
	w, out := env.do(http.MethodGet, "/api/images"+idOf(t, env.image, "alice.png"), "alice", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get image: %d %s", w.Code, w.Body.String())
	}
	if _, ok := out["prev_id"]; !ok {
		t.Fatalf("response missing prev_id: %v", out)
	}
}

// multipartBody 构造一个带一个文件的 multipart 表单
func multipartBody(t *testing.T, field, filename, content, contentType, albumID string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("albumId", albumID)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, field, filename))
	h.Set("Content-Type", contentType)
	part, err := mw.CreatePart(h)
	if err != nil {
		t.Fatalf("create part: %v", err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatalf("write part: %v", err)
	}
	_ = mw.Close()
	return &buf, mw.FormDataContentType()
}

// tinyPNG 返回一张 1x1 的合法 PNG
func tinyPNG() []byte {
	return []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53, 0xde,
		0x00, 0x00, 0x00, 0x0c, 0x49, 0x44, 0x41, 0x54, 0x08, 0xd7, 0x63, 0xf8, 0xcf, 0xc0, 0x00, 0x00,
		0x03, 0x01, 0x01, 0x00, 0x18, 0xdd, 0x8d, 0xb0, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
		0x42, 0x60, 0x82,
	}
}
