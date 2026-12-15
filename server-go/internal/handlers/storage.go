package handlers

import (
	"errors"
	"io"
	"log"
	"math/rand"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"hmimg-server-go/internal/config"
	"hmimg-server-go/internal/dbstate"
	"hmimg-server-go/internal/httpx"
	"hmimg-server-go/internal/middleware"
	"hmimg-server-go/internal/models"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// StorageHandler 相册/合集/图片存储处理器
type StorageHandler struct {
	Cfg       config.Config
	UploadDir string

	// FilesRequireAuth 开启后 /api/files/* 需要有效令牌且校验归属（FILES_REQUIRE_AUTH）
	FilesRequireAuth bool

	// KeepImageMetadata 保留图片内的拍摄时间、设备、位置等元数据（KEEP_IMAGE_METADATA），默认移除
	KeepImageMetadata bool
}

// nameCheckMu 串行化"名称查重 + 写入"过程
// 名称唯一性没有数据库唯一约束兜底，只有先查后写；不加锁时并发请求可以同时通过查重并写入重名记录
var nameCheckMu sync.Mutex

// validateName 校验相册/合集名称：去除首尾空白后 1-255 个字符
func validateName(name string) string {
	if name == "" {
		return "Name is required"
	}
	if len([]rune(name)) > 255 {
		return "Name must be at most 255 characters"
	}
	return ""
}

// db 获取当前数据库连接（来自 dbstate）
func (h StorageHandler) db() *gorm.DB {
	return dbstate.DB()
}

type createAlbumRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (h StorageHandler) CreateAlbum(c *gin.Context) {
	var req createAlbumRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if msg := validateName(req.Name); msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}
	var existing models.Album
	// 同一创建者内名称唯一（管理员全局唯一），不同用户可使用同名相册
	userIDAny, _ := c.Get(middleware.ContextUserIDKey)
	userID, _ := userIDAny.(uint32)
	nameCheckMu.Lock()
	defer nameCheckMu.Unlock()
	dup := h.db().Where("name = ?", req.Name)
	if role := middleware.CtxRole(c); role != "admin" {
		dup = dup.Where("created_by = ?", userID)
	}
	if err := dup.First(&existing).Error; err == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Album name already exists"})
		return
	}
	album := models.Album{Name: req.Name, Description: req.Description, CreatedBy: &userID}
	if err := h.db().Create(&album).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create album"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": album.ID, "name": album.Name, "description": album.Description})
}

func (h StorageHandler) GetAlbums(c *gin.Context) {
	userID, role, _ := middleware.CtxUser(c)
	q := h.db().Model(&models.Album{})
	// 普通用户看不到全隐私相册与未获授权的公开隐私相册；共享相册可见，能否上传由 can_upload 区分
	if role != "admin" {
		q = q.Where("created_by = ? OR visibility = ? OR (visibility = ? AND id IN (SELECT album_id FROM hmimg_album_grants WHERE user_id = ?))",
			userID, models.AlbumVisibilityShared, models.AlbumVisibilityDropbox, userID)
	}
	var albums []models.Album
	if err := q.Order("id DESC").Find(&albums).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load albums"})
		return
	}
	granted := h.grantedAlbumIDs(userID)
	out := make([]gin.H, 0, len(albums))
	for _, a := range albums {
		j := albumToJSON(a)
		// 当前用户能否向该相册上传，前端据此过滤上传目标
		j["can_upload"] = albumUploadable(role, userID, a, granted[a.ID])
		out = append(out, j)
	}
	c.JSON(http.StatusOK, out)
}

// grantedAlbumIDs 返回用户被逐个授权可上传的公开隐私相册 ID 集合
func (h StorageHandler) grantedAlbumIDs(userID uint32) map[uint32]bool {
	var ids []uint32
	_ = h.db().Model(&models.AlbumGrant{}).Where("user_id = ?", userID).Pluck("album_id", &ids).Error
	set := make(map[uint32]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

// albumVisible 判断相册是否归当前用户管理（创建者本人或管理员）
func albumVisible(role string, userID uint32, a models.Album) bool {
	return role == "admin" || (a.CreatedBy != nil && *a.CreatedBy == userID)
}

// albumReadable 判断用户能否查看相册本身：属主与管理员始终可以；
// 其他登录用户可以查看共享相册，以及被授权的公开隐私相册（只能看到自己上传的图片，见 VisibleImageSubquery）；
// 未授权的公开隐私相册与全隐私相册不可见。granted 表示当前用户已被授权向该相册上传
func albumReadable(role string, userID uint32, a models.Album, granted bool) bool {
	if albumVisible(role, userID, a) {
		return true
	}
	switch a.Visibility {
	case models.AlbumVisibilityShared:
		return true
	case models.AlbumVisibilityDropbox:
		return granted
	}
	return false
}

// albumUploadable 判断用户能否向相册上传：属主与管理员始终可以；
// 其他登录用户可向共享相册上传，公开隐私相册仅限被逐个授权的用户，全隐私相册仅限属主
func albumUploadable(role string, userID uint32, a models.Album, granted bool) bool {
	if albumVisible(role, userID, a) {
		return true
	}
	switch a.Visibility {
	case models.AlbumVisibilityShared:
		return true
	case models.AlbumVisibilityDropbox:
		return granted
	}
	return false
}

// isGranted 单个相册的授权查询，供非列表场景使用
func (h StorageHandler) isGranted(albumID, userID uint32) bool {
	var n int64
	_ = h.db().Model(&models.AlbumGrant{}).Where("album_id = ? AND user_id = ?", albumID, userID).Count(&n).Error
	return n > 0
}

func (h StorageHandler) GetAlbum(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	userID, role, _ := middleware.CtxUser(c)
	var album models.Album
	if err := h.db().First(&album, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Album not found"})
		return
	}
	granted := h.isGranted(album.ID, userID)
	if !albumReadable(role, userID, album, granted) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Album not found"})
		return
	}
	out := albumToJSON(album)
	// 当前用户能否向该相册上传，前端据此决定是否显示上传入口
	out["can_upload"] = albumUploadable(role, userID, album, granted)
	c.JSON(http.StatusOK, out)
}

// ============================================================
// 公开隐私相册的逐个用户授权（仅管理员）
// ============================================================

// loadAlbumForGrant 读取相册，并要求其为公开隐私相册（授权只对这一类型有意义）
func (h StorageHandler) loadAlbumForGrant(c *gin.Context) (models.Album, bool) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return models.Album{}, false
	}
	var album models.Album
	if err := h.db().First(&album, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Album not found"})
		return models.Album{}, false
	}
	if album.Visibility != models.AlbumVisibilityDropbox {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Grants only apply to dropbox albums"})
		return models.Album{}, false
	}
	return album, true
}

// GetAlbumGrants GET /albums/:id/grants 返回该相册已授权的用户列表
func (h StorageHandler) GetAlbumGrants(c *gin.Context) {
	album, ok := h.loadAlbumForGrant(c)
	if !ok {
		return
	}
	var rows []struct {
		UserID    uint32
		Username  string
		CreatedAt time.Time
	}
	if err := h.db().Table("hmimg_album_grants AS g").
		Select("g.user_id, u.username, g.created_at").
		Joins("JOIN hmimg_users AS u ON u.id = g.user_id").
		Where("g.album_id = ?", album.ID).
		Order("g.id ASC").
		Scan(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load grants"})
		return
	}
	out := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		out = append(out, gin.H{"user_id": r.UserID, "username": r.Username, "created_at": r.CreatedAt})
	}
	c.JSON(http.StatusOK, out)
}

type addAlbumGrantRequest struct {
	UserID uint32 `json:"user_id"`
}

// AddAlbumGrant POST /albums/:id/grants 把相册的上传权限授予指定普通用户
func (h StorageHandler) AddAlbumGrant(c *gin.Context) {
	album, ok := h.loadAlbumForGrant(c)
	if !ok {
		return
	}
	var req addAlbumGrantRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.UserID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "user_id is required"})
		return
	}
	var user models.User
	if err := h.db().First(&user, "id = ?", req.UserID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}
	// 管理员与属主本身拥有全部权限，不需要授权记录
	if user.Role == "admin" || (album.CreatedBy != nil && *album.CreatedBy == user.ID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "User already has full access"})
		return
	}
	grant := models.AlbumGrant{AlbumID: album.ID, UserID: user.ID}
	// 唯一索引兜底：重复授权直接视为成功，保证界面幂等
	if err := h.db().Where("album_id = ? AND user_id = ?", album.ID, user.ID).FirstOrCreate(&grant).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to grant access"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"user_id": user.ID, "username": user.Username})
}

// RemoveAlbumGrant DELETE /albums/:id/grants/:userId 撤销某个用户的上传权限
// 撤销后该用户立即失去对该相册的访问（相册与其先前上传的图片均不可见）
func (h StorageHandler) RemoveAlbumGrant(c *gin.Context) {
	album, ok := h.loadAlbumForGrant(c)
	if !ok {
		return
	}
	userID, ok := parseUintParam(c, "userId")
	if !ok {
		return
	}
	if err := h.db().Where("album_id = ? AND user_id = ?", album.ID, userID).Delete(&models.AlbumGrant{}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to revoke access"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// GetCollectionPath GET /collections/:id/path
// 返回从根到当前合集的祖先链（不含自身），供前端渲染面包屑；
// 任一祖先对当前用户不可见时返回 404，避免泄露合集名称
func (h StorageHandler) GetCollectionPath(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	userID, role, _ := middleware.CtxUser(c)
	var current models.Collection
	if err := h.db().First(&current, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Collection not found"})
		return
	}
	if !collectionVisible(role, userID, current) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Collection not found"})
		return
	}

	// 自下而上沿"包含关系"回溯；后端已阻止循环嵌套，visited 仅作兜底
	path := make([]gin.H, 0)
	visited := map[uint32]bool{current.ID: true}
	childID := current.ID
	for {
		var parent models.Collection
		err := h.db().
			Where("id = (SELECT collection_id FROM hmimg_collection_items WHERE item_type = ? AND item_id = ?)", "collection", childID).
			First(&parent).Error
		if err != nil {
			break
		}
		if visited[parent.ID] {
			break
		}
		visited[parent.ID] = true
		if !collectionVisible(role, userID, parent) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Collection not found"})
			return
		}
		path = append([]gin.H{{"id": parent.ID, "name": parent.Name}}, path...)
		childID = parent.ID
	}
	c.JSON(http.StatusOK, path)
}

// updateAlbumRequest 未提供的字段保持原值（指针为 nil 表示不修改）
// visibility 仅管理员可修改：决定其他登录用户能否查看相册、能否向其中上传
type updateAlbumRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Visibility  *string `json:"visibility"`
}

func (h StorageHandler) UpdateAlbum(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	var req updateAlbumRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	if req.Visibility != nil && !models.IsValidAlbumVisibility(*req.Visibility) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid visibility"})
		return
	}
	var album models.Album
	if err := h.db().First(&album, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Album not found"})
		return
	}
	roleAny, _ := c.Get(middleware.ContextRoleKey)
	role, _ := roleAny.(string)
	userIDAny, _ := c.Get(middleware.ContextUserIDKey)
	userID, _ := userIDAny.(uint32)
	if role != "admin" && (album.CreatedBy == nil || *album.CreatedBy != userID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	// 可见性是管理员的授权行为，相册属主本人也不能自行更改
	if req.Visibility != nil {
		if role != "admin" {
			c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
			return
		}
		album.Visibility = *req.Visibility
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if msg := validateName(name); msg != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": msg})
			return
		}
		if name != album.Name {
			// 同一创建者内查重（排除自身）
			var existing models.Album
			dup := h.db().Where("name = ? AND id <> ?", name, album.ID)
			if role != "admin" {
				dup = dup.Where("created_by = ?", userID)
			}
			if err := dup.First(&existing).Error; err == nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Album name already exists"})
				return
			}
			album.Name = name
		}
	}
	if req.Description != nil {
		album.Description = *req.Description
	}
	if err := h.db().Save(&album).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update album"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Album updated", "id": id})
}

func (h StorageHandler) DeleteAlbum(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	var album models.Album
	if err := h.db().First(&album, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Album not found"})
		return
	}
	roleAny, _ := c.Get(middleware.ContextRoleKey)
	role, _ := roleAny.(string)
	userIDAny, _ := c.Get(middleware.ContextUserIDKey)
	userID, _ := userIDAny.(uint32)
	if role != "admin" && (album.CreatedBy == nil || *album.CreatedBy != userID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var images []models.Image
	if err := h.db().Where("album_id = ?", id).Find(&images).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load images"})
		return
	}

	// 先提交数据库事务，成功后再删除磁盘文件。
	// 顺序反过来时，一旦事务失败，记录仍然存在而文件已经丢失
	if err := h.db().Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("album_id = ?", id).Delete(&models.Image{}).Error; err != nil {
			return err
		}
		if err := tx.Where("item_type = ? AND item_id = ?", "album", id).Delete(&models.CollectionItem{}).Error; err != nil {
			return err
		}
		// 相册删除后其逐个授权记录一并清理
		if err := tx.Where("album_id = ?", id).Delete(&models.AlbumGrant{}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&models.Album{}, "id = ?", id).Error; err != nil {
			return err
		}
		return nil
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete album"})
		return
	}

	// 事务提交成功后清理磁盘文件与缩略图（尽力而为，失败仅记录日志）
	for _, img := range images {
		_ = os.Remove(filepath.Join(h.UploadDir, img.Path))
		_ = os.Remove(thumbPath(h.UploadDir, img.Filename))
	}

	c.JSON(http.StatusOK, gin.H{"message": "Album deleted"})
}

type createCollectionRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (h StorageHandler) CreateCollection(c *gin.Context) {
	var req createCollectionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if msg := validateName(req.Name); msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}
	var existing models.Collection
	// 同一创建者内名称唯一（管理员全局唯一），不同用户可使用同名收藏集
	userIDAny, _ := c.Get(middleware.ContextUserIDKey)
	userID, _ := userIDAny.(uint32)
	nameCheckMu.Lock()
	defer nameCheckMu.Unlock()
	dup := h.db().Where("name = ?", req.Name)
	if role := middleware.CtxRole(c); role != "admin" {
		dup = dup.Where("created_by = ?", userID)
	}
	if err := dup.First(&existing).Error; err == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Collection name already exists"})
		return
	}
	col := models.Collection{Name: req.Name, Description: req.Description, CreatedBy: &userID}
	if err := h.db().Create(&col).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create collection"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": col.ID, "name": col.Name, "description": col.Description})
}

func (h StorageHandler) GetCollections(c *gin.Context) {
	userID, role, _ := middleware.CtxUser(c)
	q := h.db().Model(&models.Collection{})
	if role != "admin" {
		q = q.Where("created_by = ?", userID)
	}
	var cols []models.Collection
	if err := q.Order("id DESC").Find(&cols).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load collections"})
		return
	}
	out := make([]gin.H, 0, len(cols))
	for _, col := range cols {
		out = append(out, collectionToJSON(col))
	}
	c.JSON(http.StatusOK, out)
}

// collectionVisible 判断收藏集对当前用户是否可见（创建者本人或管理员）
func collectionVisible(role string, userID uint32, col models.Collection) bool {
	return role == "admin" || (col.CreatedBy != nil && *col.CreatedBy == userID)
}

func (h StorageHandler) GetCollection(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	userID, role, _ := middleware.CtxUser(c)
	var col models.Collection
	if err := h.db().First(&col, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Collection not found"})
		return
	}
	if !collectionVisible(role, userID, col) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Collection not found"})
		return
	}

	var items []models.CollectionItem
	if err := h.db().Where("collection_id = ?", id).Find(&items).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load collection items"})
		return
	}

	children := make([]gin.H, 0)
	if len(items) > 0 {
		// 分别收集两类子项 ID，混合类型的集合两类都要渲染
		albumIDs := make([]uint32, 0)
		colIDs := make([]uint32, 0)
		for _, it := range items {
			if it.ItemType == "album" {
				albumIDs = append(albumIDs, it.ItemID)
			} else if it.ItemType == "collection" {
				colIDs = append(colIDs, it.ItemID)
			}
		}
		if len(albumIDs) > 0 {
			var albums []models.Album
			sub := h.db().Where("id IN ?", albumIDs)
			if role != "admin" {
				sub = sub.Where("created_by = ?", userID)
			}
			_ = sub.Find(&albums).Error
			for _, a := range albums {
				j := albumToJSON(a)
				j["type"] = "album"
				children = append(children, j)
			}
		}
		if len(colIDs) > 0 {
			var cols2 []models.Collection
			sub := h.db().Where("id IN ?", colIDs)
			if role != "admin" {
				sub = sub.Where("created_by = ?", userID)
			}
			_ = sub.Find(&cols2).Error
			for _, c2 := range cols2 {
				j := collectionToJSON(c2)
				j["type"] = "collection"
				children = append(children, j)
			}
		}
	}

	out := collectionToJSON(col)
	out["children"] = children
	c.JSON(http.StatusOK, out)
}

// updateCollectionRequest 未提供的字段保持原值（指针为 nil 表示不修改）
type updateCollectionRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

type updateImageRequest struct {
	OriginalName    string `json:"original_name"`
	OriginalNameAlt string `json:"originalName"`
}

func (h StorageHandler) UpdateCollection(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	var req updateCollectionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	var col models.Collection
	if err := h.db().First(&col, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Collection not found"})
		return
	}
	roleAny, _ := c.Get(middleware.ContextRoleKey)
	role, _ := roleAny.(string)
	userIDAny, _ := c.Get(middleware.ContextUserIDKey)
	userID, _ := userIDAny.(uint32)
	if role != "admin" && (col.CreatedBy == nil || *col.CreatedBy != userID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if msg := validateName(name); msg != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": msg})
			return
		}
		if name != col.Name {
			// 同一创建者内查重（排除自身）
			var existing models.Collection
			dup := h.db().Where("name = ? AND id <> ?", name, col.ID)
			if role != "admin" {
				dup = dup.Where("created_by = ?", userID)
			}
			if err := dup.First(&existing).Error; err == nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Collection name already exists"})
				return
			}
			col.Name = name
		}
	}
	if req.Description != nil {
		col.Description = *req.Description
	}
	if err := h.db().Save(&col).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update collection"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Collection updated", "id": id})
}

func (h StorageHandler) DeleteCollection(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	var col models.Collection
	if err := h.db().First(&col, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Collection not found"})
		return
	}
	roleAny, _ := c.Get(middleware.ContextRoleKey)
	role, _ := roleAny.(string)
	userIDAny, _ := c.Get(middleware.ContextUserIDKey)
	userID, _ := userIDAny.(uint32)
	if role != "admin" && (col.CreatedBy == nil || *col.CreatedBy != userID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	if err := h.db().Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("item_type = ? AND item_id = ?", "collection", id).Delete(&models.CollectionItem{}).Error; err != nil {
			return err
		}
		if err := tx.Where("collection_id = ?", id).Delete(&models.CollectionItem{}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&models.Collection{}, "id = ?", id).Error; err != nil {
			return err
		}
		return nil
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete collection"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Collection deleted"})
}

// RemoveFromCollection DELETE /collections/:id/items/:type/:itemId
// 将相册或子合集从合集中移除；被移除的条目本身不会被删除
func (h StorageHandler) RemoveFromCollection(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	itemID, ok := parseUintParam(c, "itemId")
	if !ok {
		return
	}
	itemType := c.Param("type")
	if itemType != "album" && itemType != "collection" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid item type"})
		return
	}

	var col models.Collection
	if err := h.db().First(&col, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Collection not found"})
		return
	}
	userID, role, _ := middleware.CtxUser(c)
	if !collectionVisible(role, userID, col) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	res := h.db().Where("collection_id = ? AND item_type = ? AND item_id = ?", id, itemType, itemID).
		Delete(&models.CollectionItem{})
	if res.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to remove item"})
		return
	}
	if res.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Item not in collection"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Removed from collection"})
}

type addToCollectionRequest struct {
	CollectionID uint32 `json:"collectionId"`
	ItemType     string `json:"itemType"`
	ItemID       uint32 `json:"itemId"`
	ItemName     string `json:"itemName"`
}

func (h StorageHandler) AddToCollection(c *gin.Context) {
	var req addToCollectionRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.CollectionID == 0 || (req.ItemID == 0 && req.ItemName == "") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	if req.ItemType != "album" && req.ItemType != "collection" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid item type"})
		return
	}

	roleAny, _ := c.Get(middleware.ContextRoleKey)
	role, _ := roleAny.(string)
	userIDAny, _ := c.Get(middleware.ContextUserIDKey)
	userID, _ := userIDAny.(uint32)
	owns := func(owner *uint32) bool {
		return role == "admin" || (owner != nil && *owner == userID)
	}

	var collection models.Collection
	if err := h.db().First(&collection, "id = ?", req.CollectionID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Collection not found"})
		return
	}
	if !owns(collection.CreatedBy) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	// 按名查找时限定为当前用户可见范围，避免同名歧义命中他人条目
	scopeAlbum := func(q *gorm.DB) *gorm.DB {
		if role != "admin" {
			return q.Where("created_by = ?", userID)
		}
		return q
	}

	var itemID uint32
	if req.ItemType == "album" {
		var album models.Album
		var itemErr error
		if req.ItemID != 0 {
			itemErr = h.db().First(&album, "id = ?", req.ItemID).Error
		} else {
			itemErr = scopeAlbum(h.db().Where("name = ?", req.ItemName)).First(&album).Error
		}
		if itemErr != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Album not found"})
			return
		}
		if !owns(album.CreatedBy) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
			return
		}
		itemID = album.ID
	} else {
		var col models.Collection
		var itemErr error
		if req.ItemID != 0 {
			itemErr = h.db().First(&col, "id = ?", req.ItemID).Error
		} else {
			itemErr = scopeAlbum(h.db().Where("name = ?", req.ItemName)).First(&col).Error
		}
		if itemErr != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Target collection not found"})
			return
		}
		if col.ID == req.CollectionID {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Cannot add collection to itself"})
			return
		}
		// 循环嵌套检测：目标收藏集的祖先链不能包含当前收藏集
		if wouldCycle(h.db(), col.ID, req.CollectionID) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Cannot add collection: it would create a circular reference"})
			return
		}
		if !owns(col.CreatedBy) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
			return
		}
		itemID = col.ID
	}

	var existingOne models.CollectionItem
	if err := h.db().First(&existingOne, "collection_id = ?", req.CollectionID).Error; err == nil {
		if existingOne.ItemType != req.ItemType {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Collection cannot contain mixed types"})
			return
		}
	}

	var exists models.CollectionItem
	if err := h.db().First(&exists, "collection_id = ? AND item_type = ? AND item_id = ?", req.CollectionID, req.ItemType, itemID).Error; err == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Item already in collection"})
		return
	}

	toCreate := models.CollectionItem{CollectionID: req.CollectionID, ItemType: req.ItemType, ItemID: itemID}
	if err := h.db().Create(&toCreate).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to add item"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Added successfully"})
}

// wouldCycle 判断将 child 收藏集放入 parent 是否会形成循环嵌套：
// 从 child 沿"包含关系"向上回溯祖先链，若途经 parent 则成环
func wouldCycle(db *gorm.DB, childID, parentID uint32) bool {
	visited := map[uint32]bool{childID: true}
	queue := []uint32{childID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		// cur 被哪些收藏集直接包含
		var parents []uint32
		if err := db.Model(&models.CollectionItem{}).
			Where("item_type = ? AND item_id = ?", "collection", cur).
			Pluck("collection_id", &parents).Error; err != nil {
			return true // 查询失败按成环处理，保守拒绝
		}
		for _, pid := range parents {
			if pid == parentID {
				return true
			}
			if !visited[pid] {
				visited[pid] = true
				queue = append(queue, pid)
			}
		}
	}
	return false
}

func (h StorageHandler) GetRandomFromCollection(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	returnType := c.DefaultQuery("type", "json")

	var col models.Collection
	if err := h.db().First(&col, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Collection not found"})
		return
	}
	userID, role, _ := middleware.CtxUser(c)
	if !collectionVisible(role, userID, col) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Collection not found"})
		return
	}

	albumIDs, err := h.getAlbumIDsFromCollection(id, map[uint32]bool{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get albums"})
		return
	}
	if len(albumIDs) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "No albums in this collection"})
		return
	}

	var image models.Image
	q := h.db().Where("album_id IN ?", albumIDs)
	// 驱动名取自当前连接：通过安装向导切换数据库类型后，处理器构造时的配置已经过期
	switch strings.ToLower(h.db().Dialector.Name()) {
	case "postgres":
		q = q.Order("RANDOM()")
	default:
		q = q.Order("RAND()")
	}
	if err := q.First(&image).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "No images found in this collection"})
		return
	}

	if returnType == "redirect" {
		base := httpx.Origin(c.Request, h.Cfg.TrustProxy)
		c.Redirect(http.StatusFound, base+"/api/files/"+url.PathEscape(image.Path))
		return
	}
	c.JSON(http.StatusOK, imageToJSON(image))
}

func (h StorageHandler) getAlbumIDsFromCollection(collectionID uint32, visited map[uint32]bool) ([]uint32, error) {
	if visited[collectionID] {
		return nil, nil
	}
	visited[collectionID] = true

	var items []models.CollectionItem
	if err := h.db().Where("collection_id = ?", collectionID).Find(&items).Error; err != nil {
		return nil, err
	}
	var albumIDs []uint32
	for _, it := range items {
		if it.ItemType == "album" {
			albumIDs = append(albumIDs, it.ItemID)
			continue
		}
		if it.ItemType == "collection" {
			childAlbumIDs, err := h.getAlbumIDsFromCollection(it.ItemID, visited)
			if err != nil {
				return nil, err
			}
			albumIDs = append(albumIDs, childAlbumIDs...)
		}
	}
	return albumIDs, nil
}

func (h StorageHandler) UploadImages(c *gin.Context) {
	albumIDStr := c.PostForm("albumId")
	if albumIDStr == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Album ID required"})
		return
	}
	albumID64, err := strconv.ParseUint(albumIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Album ID required"})
		return
	}
	albumID := uint32(albumID64)

	var album models.Album
	if err := h.db().First(&album, "id = ?", albumID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Album not found"})
		return
	}
	// 归属与可见性校验：普通用户只能上传到自己创建的相册、共享相册或被授权的公开隐私相册
	uploaderID, uploaderRole, _ := middleware.CtxUser(c)
	if !albumUploadable(uploaderRole, uploaderID, album, h.isGranted(album.ID, uploaderID)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	form, err := c.MultipartForm()
	if err != nil || form == nil {
		// http.MaxBytesReader 触发的超限在这里表现为 multipart 解析错误
		if err != nil && strings.Contains(err.Error(), "http: request body too large") {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "Request body too large"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "No files uploaded"})
		return
	}
	files := form.File["images"]
	if len(files) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No files uploaded"})
		return
	}
	if len(files) > 20 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Too many files"})
		return
	}

	userIDAny, _ := c.Get(middleware.ContextUserIDKey)
	userID, _ := userIDAny.(uint32)

	insertedIDs := make([]uint32, 0, len(files))
	failedFiles := make([]gin.H, 0)
	var firstFilename string
	for _, file := range files {
		// 类型以文件内容为准；存储扩展名取自探测结果，不沿用上传时的原始扩展名
		mimeType, ext, ok := detectImageType(file)
		if !ok {
			failedFiles = append(failedFiles, gin.H{"filename": file.Filename, "error": "Invalid file type. Only JPEG, PNG, GIF, and WebP are allowed."})
			continue
		}
		filename := uniqueFilename(h.UploadDir, ext)
		dst := filepath.Join(h.UploadDir, filename)
		if err := c.SaveUploadedFile(file, dst); err != nil {
			failedFiles = append(failedFiles, gin.H{"filename": file.Filename, "error": "Failed to save file"})
			continue
		}
		// 默认移除图片内的拍摄时间、设备、位置等元数据；KEEP_IMAGE_METADATA=true 时保留
		if !h.KeepImageMetadata {
			if err := stripImageMetadata(dst); err != nil {
				log.Printf("WARN: failed to strip metadata from %s: %v", filename, err)
			}
		}
		size := file.Size
		if fi, statErr := os.Stat(dst); statErr == nil {
			size = fi.Size()
		}
		// 上传时生成缩略图；失败不影响上传，列表页会回退到原图
		generateThumb(h.UploadDir, filename)
		img := models.Image{
			Filename:     filename,
			OriginalName: file.Filename,
			Path:         filename,
			Size:         size,
			Mimetype:     mimeType,
			AlbumID:      albumID,
			UploadedBy:   &userID,
		}
		if img.Mimetype == "" {
			img.Mimetype = "application/octet-stream"
		}
		if err := h.db().Create(&img).Error; err != nil {
			_ = os.Remove(dst)
			failedFiles = append(failedFiles, gin.H{"filename": file.Filename, "error": "Failed to record image"})
			continue
		}
		if firstFilename == "" {
			firstFilename = filename
		}
		insertedIDs = append(insertedIDs, img.ID)
	}

	if len(insertedIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No files uploaded successfully", "failures": failedFiles})
		return
	}

	if album.CoverImage == nil && firstFilename != "" {
		cover := firstFilename
		album.CoverImage = &cover
		if err := h.db().Save(&album).Error; err != nil {
			log.Printf("WARN: failed to set album %d cover image: %v", album.ID, err)
		}
	}

	c.JSON(http.StatusOK, gin.H{"ids": insertedIDs, "count": len(insertedIDs), "failures": failedFiles})
}

func (h StorageHandler) GetUploadedFile(c *gin.Context) {
	relPath, err := sanitizeUploadPath(c.Param("path"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid file path"})
		return
	}

	// /api/files/thumbs/<文件名> 为缩略图，与原图共用同一条图片记录
	fullPath := filepath.Join(h.UploadDir, relPath)
	contentType := "application/octet-stream"
	recordPath := relPath
	if original, isThumb := thumbFilename(relPath); isThumb {
		recordPath = original
		contentType = "image/jpeg" // 缩略图统一为 JPEG 内容，沿用原文件名
	}

	// 开启 FILES_REQUIRE_AUTH 后，文件访问须携带有效令牌（Header 或 cookie），
	// 且普通用户只能读取自己可见的图片
	if h.FilesRequireAuth {
		userID, role, ok := middleware.CtxUser(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			return
		}
		var img models.Image
		q := h.db().Where("path = ?", recordPath)
		q = middleware.VisibleImageSubquery(q, userID, role)
		if err := q.First(&img).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "File not found"})
			return
		}
	}

	if recordPath != relPath {
		// 缩略图尚不存在（上传时生成失败或为旧图片）：按需补生成，
		// 并发请求数受限以控制解码内存；无法生成时回退到原图
		if _, statErr := os.Stat(fullPath); statErr != nil {
			thumbSem <- struct{}{}
			generated := generateThumb(h.UploadDir, recordPath)
			<-thumbSem
			if !generated {
				fullPath = filepath.Join(h.UploadDir, recordPath)
			}
		}
	}

	fi, statErr := os.Stat(fullPath)
	if statErr != nil || fi.IsDir() {
		c.JSON(http.StatusNotFound, gin.H{"error": "File not found"})
		return
	}

	// 响应类型由服务端按存储扩展名指定，不交给浏览器按内容或扩展名猜测。
	// 白名单以外的扩展名一律按二进制流返回，历史遗留的可疑文件也不会被当作网页执行
	if ct, ok := imageContentTypes[filepath.Ext(fullPath)]; ok && recordPath == relPath {
		contentType = ct
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'")
	c.Header("Content-Disposition", "inline")
	c.Header("Content-Type", contentType)
	c.File(fullPath)
}

func (h StorageHandler) GetImages(c *gin.Context) {
	userID, role, _ := middleware.CtxUser(c)
	q := h.db().Model(&models.Image{}).Order("id DESC")
	// 数据隔离：普通用户仅可见自己上传或自己相册内的图片
	q = middleware.VisibleImageSubquery(q, userID, role)
	if albumIDStr := c.Query("albumId"); albumIDStr != "" {
		if albumID64, err := strconv.ParseUint(albumIDStr, 10, 32); err == nil {
			q = q.Where("album_id = ?", uint32(albumID64))
		}
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load images"})
		return
	}

	page, pageSize := paginationParams(c)
	var images []models.Image
	if err := q.Limit(pageSize).Offset((page - 1) * pageSize).Find(&images).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load images"})
		return
	}
	out := make([]gin.H, 0, len(images))
	for _, img := range images {
		out = append(out, imageToJSON(img))
	}
	c.JSON(http.StatusOK, gin.H{"items": out, "total": total, "page": page, "pageSize": pageSize})
}

func paginationParams(c *gin.Context) (int, int) {
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 {
		page = 1
	}
	pageSize, err := strconv.Atoi(c.DefaultQuery("pageSize", "50"))
	if err != nil || pageSize < 1 {
		pageSize = 50
	}
	if pageSize > 200 {
		pageSize = 200
	}
	return page, pageSize
}

func (h StorageHandler) GetImage(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	userID, role, _ := middleware.CtxUser(c)
	var img models.Image
	// 数据隔离：普通用户仅能获取自己可见的图片
	q := h.db().Order("id DESC").Where("id = ?", id)
	q = middleware.VisibleImageSubquery(q, userID, role)
	if err := q.First(&img).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Image not found"})
		return
	}
	var album models.Album
	albumErr := h.db().First(&album, "id = ?", img.AlbumID).Error
	out := imageToJSON(img)
	// 当前用户能否修改/删除这张图片，前端据此显示操作入口
	out["can_edit"] = h.canModifyImage(role, userID, img)
	if albumErr != nil || album.Name == "" {
		out["album_name"] = nil
	} else {
		out["album_name"] = album.Name
	}

	// 相邻图片：图库按 id 倒序展示，因此"上一张"是 id 更大的那张，"下一张"是 id 更小的那张。
	// 由服务端计算，相册图片数量超过单页上限时翻页依然正确
	neighbor := func(cond string, order string) interface{} {
		var n models.Image
		nq := h.db().Model(&models.Image{}).Where("album_id = ?", img.AlbumID).Where(cond, id).Order(order)
		nq = middleware.VisibleImageSubquery(nq, userID, role)
		if err := nq.First(&n).Error; err != nil {
			return nil
		}
		return n.ID
	}
	out["prev_id"] = neighbor("id > ?", "id ASC")
	out["next_id"] = neighbor("id < ?", "id DESC")

	c.JSON(http.StatusOK, out)
}

// canModifyImage 判断用户能否修改或删除图片：管理员、上传者，或图片所在相册的创建者
// 相册主人对自己相册内的图片拥有管理权，即使图片是他人（如管理员）上传的
func (h StorageHandler) canModifyImage(role string, userID uint32, img models.Image) bool {
	if role == "admin" {
		return true
	}
	if img.UploadedBy != nil && *img.UploadedBy == userID {
		return true
	}
	var album models.Album
	if err := h.db().Select("created_by").First(&album, "id = ?", img.AlbumID).Error; err == nil {
		return albumVisible(role, userID, album)
	}
	return false
}

func (h StorageHandler) UpdateImage(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}

	var req updateImageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}

	name := strings.TrimSpace(req.OriginalName)
	if name == "" {
		name = strings.TrimSpace(req.OriginalNameAlt)
	}
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Image name is required"})
		return
	}

	var img models.Image
	if err := h.db().First(&img, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Image not found"})
		return
	}

	roleAny, _ := c.Get(middleware.ContextRoleKey)
	role, _ := roleAny.(string)
	userIDAny, _ := c.Get(middleware.ContextUserIDKey)
	userID, _ := userIDAny.(uint32)
	if !h.canModifyImage(role, userID, img) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	img.OriginalName = name
	if err := h.db().Save(&img).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update image"})
		return
	}

	c.JSON(http.StatusOK, imageToJSON(img))
}

func (h StorageHandler) DeleteImage(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}

	var img models.Image
	if err := h.db().First(&img, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Image not found"})
		return
	}

	roleAny, _ := c.Get(middleware.ContextRoleKey)
	role, _ := roleAny.(string)
	userIDAny, _ := c.Get(middleware.ContextUserIDKey)
	userID, _ := userIDAny.(uint32)
	if !h.canModifyImage(role, userID, img) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	if err := h.db().Delete(&models.Image{}, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete image"})
		return
	}
	_ = os.Remove(filepath.Join(h.UploadDir, img.Path))
	_ = os.Remove(thumbPath(h.UploadDir, img.Filename))

	var album models.Album
	if err := h.db().First(&album, "id = ?", img.AlbumID).Error; err == nil {
		if album.CoverImage != nil && *album.CoverImage == img.Filename {
			var next models.Image
			if err := h.db().Where("album_id = ?", img.AlbumID).Order("id ASC").First(&next).Error; err == nil {
				cover := next.Filename
				album.CoverImage = &cover
			} else {
				album.CoverImage = nil
			}
			if err := h.db().Save(&album).Error; err != nil {
				log.Printf("WARN: failed to update album %d cover after deletion: %v", album.ID, err)
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{"message": "Image deleted"})
}

func parseUintParam(c *gin.Context, key string) (uint32, bool) {
	idStr := c.Param(key)
	id64, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil || id64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid id"})
		return 0, false
	}
	return uint32(id64), true
}

func sanitizeUploadPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "/")
	if trimmed == "" {
		return "", errors.New("empty path")
	}
	// 存储的文件名由服务端生成，不含反斜杠。统一拒绝，避免 Windows 风格路径的判定结果随操作系统变化
	if strings.Contains(trimmed, "\\") {
		return "", errors.New("invalid path")
	}

	cleaned := filepath.Clean(trimmed)
	if cleaned == "." || cleaned == "" {
		return "", errors.New("empty path")
	}
	if filepath.IsAbs(cleaned) || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", errors.New("invalid path")
	}
	// 拒绝隐藏文件：上传目录内的锁文件、探针等内部文件不应可经文件接口读取
	if strings.HasPrefix(filepath.Base(cleaned), ".") {
		return "", errors.New("invalid path")
	}

	return cleaned, nil
}

func albumToJSON(a models.Album) gin.H {
	var cover interface{} = nil
	if a.CoverImage != nil {
		cover = *a.CoverImage
	}
	var createdBy interface{} = nil
	if a.CreatedBy != nil {
		createdBy = *a.CreatedBy
	}
	return gin.H{
		"id":          a.ID,
		"name":        a.Name,
		"description": a.Description,
		"created_by":  createdBy,
		"cover_image": cover,
		"visibility":  a.Visibility,
		"created_at":  a.CreatedAt,
		"updated_at":  a.UpdatedAt,
	}
}

func collectionToJSON(col models.Collection) gin.H {
	var createdBy interface{} = nil
	if col.CreatedBy != nil {
		createdBy = *col.CreatedBy
	}
	return gin.H{
		"id":          col.ID,
		"name":        col.Name,
		"description": col.Description,
		"created_by":  createdBy,
		"created_at":  col.CreatedAt,
		"updated_at":  col.UpdatedAt,
	}
}

func imageToJSON(img models.Image) gin.H {
	var uploadedBy interface{} = nil
	if img.UploadedBy != nil {
		uploadedBy = *img.UploadedBy
	}
	return gin.H{
		"id":            img.ID,
		"filename":      img.Filename,
		"original_name": img.OriginalName,
		"path":          img.Path,
		"size":          img.Size,
		"mimetype":      img.Mimetype,
		"album_id":      img.AlbumID,
		"uploaded_by":   uploadedBy,
		"created_at":    img.CreatedAt,
		"updated_at":    img.UpdatedAt,
	}
}

// uniqueFilename 生成不重复的存储文件名；扩展名 ext 由服务端按图片类型映射得出
func uniqueFilename(uploadDir, ext string) string {
	for {
		filename := strconv.FormatInt(time.Now().UnixMilli(), 10) + "-" + strconv.Itoa(rand.Intn(1_000_000_000)) + ext
		if _, err := os.Stat(filepath.Join(uploadDir, filename)); os.IsNotExist(err) {
			return filename
		}
	}
}

// allowedImageTypes 允许上传的图片类型：内容探测出的 MIME → 存储时使用的扩展名
var allowedImageTypes = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

// imageContentTypes 下载时按存储扩展名回应的 MIME；不在此表内的扩展名一律按二进制流返回
var imageContentTypes = map[string]string{
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".gif":  "image/gif",
	".webp": "image/webp",
}

// detectImageType 读取文件头探测真实图片类型
//
// 不信任客户端声明的 Content-Type：它由请求方自行填写，可以伪造。
// 返回的 ext 用于生成存储文件名，使可执行内容无法带着 HTML 等原始扩展名落盘
func detectImageType(file *multipart.FileHeader) (mimeType, ext string, ok bool) {
	f, err := file.Open()
	if err != nil {
		return "", "", false
	}
	defer f.Close()
	buf := make([]byte, 512)
	n, _ := io.ReadFull(f, buf)
	mimeType = http.DetectContentType(buf[:n])
	ext, ok = allowedImageTypes[mimeType]
	return mimeType, ext, ok
}
