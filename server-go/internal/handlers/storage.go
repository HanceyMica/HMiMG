package handlers

import (
	"errors"
	"log"
	"math/rand"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
	DBDriver  string
	UploadDir string

	// FilesRequireAuth 开启后 /api/files/* 需要有效令牌且校验归属（FILES_REQUIRE_AUTH）
	FilesRequireAuth bool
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
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Name) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	var existing models.Album
	// 同一创建者内名称唯一（管理员全局唯一），不同用户可使用同名相册
	userIDAny, _ := c.Get(middleware.ContextUserIDKey)
	userID, _ := userIDAny.(uint32)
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
	if role != "admin" {
		q = q.Where("created_by = ?", userID)
	}
	var albums []models.Album
	if err := q.Order("id DESC").Find(&albums).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load albums"})
		return
	}
	out := make([]gin.H, 0, len(albums))
	for _, a := range albums {
		out = append(out, albumToJSON(a))
	}
	c.JSON(http.StatusOK, out)
}

// albumVisible 判断相册对当前用户是否可见（创建者本人或管理员）
func albumVisible(role string, userID uint32, a models.Album) bool {
	return role == "admin" || (a.CreatedBy != nil && *a.CreatedBy == userID)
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
	if !albumVisible(role, userID, album) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Album not found"})
		return
	}
	c.JSON(http.StatusOK, albumToJSON(album))
}

type updateAlbumRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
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
	if req.Name != "" && req.Name != album.Name {
		// 同一创建者内查重（排除自身）
		var existing models.Album
		dup := h.db().Where("name = ? AND id <> ?", req.Name, album.ID)
		if role != "admin" {
			dup = dup.Where("created_by = ?", userID)
		}
		if err := dup.First(&existing).Error; err == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Album name already exists"})
			return
		}
		album.Name = req.Name
	}
	album.Description = req.Description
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
	_ = h.db().Where("album_id = ?", id).Find(&images).Error
	for _, img := range images {
		_ = os.Remove(filepath.Join(h.UploadDir, img.Path))
	}

	if err := h.db().Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("album_id = ?", id).Delete(&models.Image{}).Error; err != nil {
			return err
		}
		if err := tx.Where("item_type = ? AND item_id = ?", "album", id).Delete(&models.CollectionItem{}).Error; err != nil {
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

	c.JSON(http.StatusOK, gin.H{"message": "Album deleted"})
}

type createCollectionRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (h StorageHandler) CreateCollection(c *gin.Context) {
	var req createCollectionRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Name) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	var existing models.Collection
	// 同一创建者内名称唯一（管理员全局唯一），不同用户可使用同名收藏集
	userIDAny, _ := c.Get(middleware.ContextUserIDKey)
	userID, _ := userIDAny.(uint32)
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

type updateCollectionRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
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
	if req.Name != "" && req.Name != col.Name {
		// 同一创建者内查重（排除自身）
		var existing models.Collection
		dup := h.db().Where("name = ? AND id <> ?", req.Name, col.ID)
		if role != "admin" {
			dup = dup.Where("created_by = ?", userID)
		}
		if err := dup.First(&existing).Error; err == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Collection name already exists"})
			return
		}
		col.Name = req.Name
	}
	col.Description = req.Description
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
	dialect := strings.ToLower(h.DBDriver)
	if dialect == "postgres" || dialect == "pg" || dialect == "postgresql" {
		q = q.Order("RANDOM()")
	} else {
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
	// 归属校验：普通用户只能上传到自己创建的相册
	uploaderID, uploaderRole, _ := middleware.CtxUser(c)
	if !albumVisible(uploaderRole, uploaderID, album) {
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
		if ok := isAllowedMime(file); !ok {
			failedFiles = append(failedFiles, gin.H{"filename": file.Filename, "error": "Invalid file type. Only JPEG, PNG, GIF, and WebP are allowed."})
			continue
		}
		filename := uniqueFilename(h.UploadDir, file.Filename)
		dst := filepath.Join(h.UploadDir, filename)
		if err := c.SaveUploadedFile(file, dst); err != nil {
			failedFiles = append(failedFiles, gin.H{"filename": file.Filename, "error": "Failed to save file"})
			continue
		}
		img := models.Image{
			Filename:     filename,
			OriginalName: file.Filename,
			Path:         filename,
			Size:         file.Size,
			Mimetype:     file.Header.Get("Content-Type"),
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

	// 开启 FILES_REQUIRE_AUTH 后，文件访问须携带有效令牌（Header 或 cookie），
	// 且普通用户只能读取自己可见的图片
	if h.FilesRequireAuth {
		userID, role, ok := middleware.CtxUser(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			return
		}
		var img models.Image
		q := h.db().Where("path = ?", relPath)
		q = middleware.VisibleImageSubquery(q, userID, role)
		if err := q.First(&img).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "File not found"})
			return
		}
	}

	fullPath := filepath.Join(h.UploadDir, relPath)
	fi, statErr := os.Stat(fullPath)
	if statErr != nil || fi.IsDir() {
		c.JSON(http.StatusNotFound, gin.H{"error": "File not found"})
		return
	}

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
	if albumErr != nil || album.Name == "" {
		out["album_name"] = nil
	} else {
		out["album_name"] = album.Name
	}
	c.JSON(http.StatusOK, out)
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
	if role != "admin" && (img.UploadedBy == nil || *img.UploadedBy != userID) {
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
	if role != "admin" && (img.UploadedBy == nil || *img.UploadedBy != userID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	if err := h.db().Delete(&models.Image{}, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete image"})
		return
	}
	_ = os.Remove(filepath.Join(h.UploadDir, img.Path))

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

	cleaned := filepath.Clean(trimmed)
	if cleaned == "." || cleaned == "" {
		return "", errors.New("empty path")
	}
	if filepath.IsAbs(cleaned) || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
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

func uniqueFilename(uploadDir, original string) string {
	ext := filepath.Ext(original)
	if ext == "" {
		ext = ".bin"
	}
	for {
		filename := strconv.FormatInt(time.Now().UnixMilli(), 10) + "-" + strconv.Itoa(rand.Intn(1_000_000_000)) + ext
		if _, err := os.Stat(filepath.Join(uploadDir, filename)); os.IsNotExist(err) {
			return filename
		}
	}
}

func isAllowedMime(file *multipart.FileHeader) bool {
	ct := file.Header.Get("Content-Type")
	allowed := map[string]bool{
		"image/jpeg": true,
		"image/png":  true,
		"image/gif":  true,
		"image/webp": true,
	}
	if allowed[ct] {
		return true
	}
	f, err := file.Open()
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 512)
	n, _ := f.Read(buf)
	detected := http.DetectContentType(buf[:n])
	return allowed[detected]
}
