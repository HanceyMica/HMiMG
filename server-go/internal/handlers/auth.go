package handlers

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"hmimg-server-go/internal/auth"
	"hmimg-server-go/internal/config"
	"hmimg-server-go/internal/dbstate"
	"hmimg-server-go/internal/middleware"
	"hmimg-server-go/internal/models"
	"hmimg-server-go/internal/ratelimit"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// AuthHandler 认证与用户管理处理器
type AuthHandler struct {
	Cfg config.Config

	// UploadDir 上传目录绝对路径，删除用户时用于清理其名下图片文件
	UploadDir string

	// loginLockout 登录失败锁定器：同一账号自同一来源地址连续失败 5 次锁定 15 分钟
	loginLockout *ratelimit.Lockout
}

// NewAuthHandler 构造 AuthHandler 并初始化登录锁定器
func NewAuthHandler(cfg config.Config) AuthHandler {
	return AuthHandler{Cfg: cfg, UploadDir: cfg.UploadDir, loginLockout: ratelimit.NewLockout(5, 15*time.Minute)}
}

// emailRe 常见邮箱格式（非严格 RFC，仅拦截明显错误输入）
var emailRe = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

// validateUsername 校验用户名：2-64 个字符，字母/数字/下划线/连字符/中文
// 返回错误消息，空串表示通过
func validateUsername(name string) string {
	if len([]rune(name)) < 2 {
		return "Username must be at least 2 characters"
	}
	if len([]rune(name)) > 64 {
		return "Username must be at most 64 characters"
	}
	if !usernameRe.MatchString(name) {
		return "Username may only contain letters, digits, underscores, hyphens and CJK characters"
	}
	return ""
}

var usernameRe = regexp.MustCompile(`^[\p{Han}\p{Hiragana}\p{Katakana}a-zA-Z0-9_-]+$`)

// db 获取当前数据库连接（来自 dbstate，安装完成后动态生效）
func (h AuthHandler) db() *gorm.DB {
	return dbstate.DB()
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (h AuthHandler) Login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}

	// 登录失败锁定：同一账号从同一来源地址连续失败 5 次锁定 15 分钟。
	// 锁定键包含来源地址：只按账号计数时，任何人都能靠反复输错密码把包括管理员在内的账号锁死
	accountKey := "account:" + req.Username + "|" + c.ClientIP()
	if remain := h.loginLockout.Locked(accountKey); remain > 0 {
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error":       "Account temporarily locked due to repeated failed logins",
			"retry_after": int(remain.Seconds()) + 1,
		})
		return
	}

	var user models.User
	if err := h.db().First(&user, "username = ?", req.Username).Error; err != nil {
		h.loginLockout.Fail(accountKey)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid credentials"})
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(req.Password)) != nil {
		h.loginLockout.Fail(accountKey)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid credentials"})
		return
	}
	h.loginLockout.Success(accountKey)
	token, err := auth.SignToken(user, h.Cfg.JWTSecret)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to sign token"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"token": token,
		"user":  gin.H{"id": user.ID, "username": user.Username, "role": user.Role},
	})
}

type registerRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Email    string `json:"email"`
	Phone    string `json:"phone"`
}

func (h AuthHandler) Register(c *gin.Context) {
	var req registerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	// 输入校验：与安装向导规则保持一致
	req.Username = strings.TrimSpace(req.Username)
	if msg := validateUsername(req.Username); msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}
	if len(req.Password) < 8 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Password must be at least 8 characters"})
		return
	}
	req.Email = strings.TrimSpace(req.Email)
	if req.Email != "" && !emailRe.MatchString(req.Email) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid email address"})
		return
	}

	settings, err := loadSettingsMap(h.db())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load settings"})
		return
	}
	if settings["allow_registration"] != "true" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Registration is closed"})
		return
	}
	maxUsers, _ := strconv.Atoi(defaultString(settings["max_users"], "100"))

	hashed, err := bcrypt.GenerateFromPassword([]byte(req.Password), 10)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to hash password"})
		return
	}
	user := models.User{
		Username: req.Username,
		Password: string(hashed),
		Email:    req.Email,
		Phone:    req.Phone,
		Role:     "user",
	}

	registerErr := h.db().Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&models.User{}).Count(&count).Error; err != nil {
			return &registerFailure{http.StatusInternalServerError, "Failed to check user limit"}
		}
		if count >= int64(maxUsers) {
			return &registerFailure{http.StatusForbidden, "User limit reached"}
		}
		var existing models.User
		err := tx.First(&existing, "username = ?", req.Username).Error
		if err == nil {
			return &registerFailure{http.StatusBadRequest, "Username taken"}
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return &registerFailure{http.StatusInternalServerError, "Failed to check username"}
		}
		if err := tx.Create(&user).Error; err != nil {
			var dup models.User
			if q := tx.First(&dup, "username = ?", req.Username).Error; q == nil {
				return &registerFailure{http.StatusBadRequest, "Username taken"}
			}
			return &registerFailure{http.StatusInternalServerError, "Failed to create user"}
		}
		return nil
	})
	if registerErr != nil {
		var rf *registerFailure
		if errors.As(registerErr, &rf) {
			c.JSON(rf.status, gin.H{"error": rf.message})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create user"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Registered successfully"})
}

type registerFailure struct {
	status  int
	message string
}

func (e *registerFailure) Error() string {
	return e.message
}

type updateProfileRequest struct {
	Username       *string `json:"username"`
	Email          *string `json:"email"`
	Phone          *string `json:"phone"`
	OldPassword    *string `json:"oldPassword"`
	NewPassword    *string `json:"password"`
	ConfirmNewPass *string `json:"confirmPassword"`
}

func (h AuthHandler) UpdateProfile(c *gin.Context) {
	userIDAny, _ := c.Get(middleware.ContextUserIDKey)
	userID, _ := userIDAny.(uint32)

	var req updateProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}

	var user models.User
	if err := h.db().First(&user, "id = ?", userID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}

	updates := map[string]interface{}{}
	if req.Username != nil && *req.Username != "" {
		newName := strings.TrimSpace(*req.Username)
		if msg := validateUsername(newName); msg != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": msg})
			return
		}
		if newName != user.Username {
			var existing models.User
			if err := h.db().First(&existing, "username = ?", newName).Error; err == nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Username taken"})
				return
			}
			updates["username"] = newName
		}
	}
	if req.Email != nil && *req.Email != "" {
		email := strings.TrimSpace(*req.Email)
		if !emailRe.MatchString(email) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid email address"})
			return
		}
		updates["email"] = email
	}
	if req.Phone != nil && *req.Phone != "" {
		updates["phone"] = strings.TrimSpace(*req.Phone)
	}

	passwordChanged := false
	if req.NewPassword != nil && *req.NewPassword != "" {
		if len(*req.NewPassword) < 8 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Password must be at least 8 characters"})
			return
		}
		if req.OldPassword == nil || *req.OldPassword == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Old password is required to set a new password"})
			return
		}
		if req.ConfirmNewPass != nil && *req.ConfirmNewPass != "" && *req.ConfirmNewPass != *req.NewPassword {
			c.JSON(http.StatusBadRequest, gin.H{"error": "The new passwords do not match!"})
			return
		}
		if bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(*req.OldPassword)) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid old password"})
			return
		}
		hashed, err := bcrypt.GenerateFromPassword([]byte(*req.NewPassword), 10)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to hash password"})
			return
		}
		updates["password"] = string(hashed)
		// 递增令牌版本：改密后该用户所有已签发令牌立即失效
		updates["token_version"] = user.TokenVersion + 1
		passwordChanged = true
	}

	if len(updates) == 0 {
		c.JSON(http.StatusOK, gin.H{"message": "Profile updated successfully", "passwordChanged": false})
		return
	}
	if err := h.db().Model(&models.User{}).Where("id = ?", userID).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update profile"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Profile updated successfully", "passwordChanged": passwordChanged})
}

func loadSettingsMap(db *gorm.DB) (map[string]string, error) {
	var settings []models.Setting
	if err := db.Find(&settings).Error; err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, s := range settings {
		out[s.Key] = s.Value
	}
	return out, nil
}

func (h AuthHandler) ListUsers(c *gin.Context) {
	var users []models.User
	if err := h.db().Order("id ASC").Find(&users).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load users"})
		return
	}
	out := make([]gin.H, 0, len(users))
	for _, u := range users {
		out = append(out, gin.H{
			"id":         u.ID,
			"username":   u.Username,
			"email":      u.Email,
			"phone":      u.Phone,
			"role":       u.Role,
			"created_at": u.CreatedAt,
		})
	}
	c.JSON(http.StatusOK, out)
}

type updateRoleRequest struct {
	Role string `json:"role"`
}

func (h AuthHandler) UpdateUserRole(c *gin.Context) {
	idStr := c.Param("id")
	id64, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil || id64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid id"})
		return
	}
	var req updateRoleRequest
	if err := c.ShouldBindJSON(&req); err != nil || (req.Role != "admin" && req.Role != "user") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid role"})
		return
	}

	var target models.User
	if err := h.db().First(&target, "id = ?", uint32(id64)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}

	selfIDAny, _ := c.Get(middleware.ContextUserIDKey)
	selfID, _ := selfIDAny.(uint32)
	if target.ID == selfID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Cannot change your own role"})
		return
	}
	if target.Role == "admin" && req.Role == "user" {
		var adminCount int64
		if err := h.db().Model(&models.User{}).Where("role = ?", "admin").Count(&adminCount).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check admins"})
			return
		}
		if adminCount <= 1 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Cannot demote the last admin"})
			return
		}
	}

	// 更新角色并递增令牌版本：旧令牌携带的角色信息即刻失效
	if err := h.db().Model(&models.User{}).Where("id = ?", target.ID).
		Updates(map[string]interface{}{"role": req.Role, "token_version": target.TokenVersion + 1}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update role"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Role updated"})
}

func (h AuthHandler) DeleteUser(c *gin.Context) {
	idStr := c.Param("id")
	id64, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil || id64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid id"})
		return
	}
	targetID := uint32(id64)

	selfIDAny, _ := c.Get(middleware.ContextUserIDKey)
	selfID, _ := selfIDAny.(uint32)
	if targetID == selfID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Cannot delete your own account"})
		return
	}

	var target models.User
	if err := h.db().First(&target, "id = ?", targetID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}
	if target.Role == "admin" {
		var adminCount int64
		if err := h.db().Model(&models.User{}).Where("role = ?", "admin").Count(&adminCount).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check admins"})
			return
		}
		if adminCount <= 1 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Cannot delete the last admin"})
			return
		}
	}

	// 级联清理该用户名下的数据：相册及其图片、收藏集，同步删除磁盘文件
	var albumIDs []uint32
	if err := h.db().Model(&models.Album{}).Where("created_by = ?", targetID).Pluck("id", &albumIDs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load user albums"})
		return
	}
	var colIDs []uint32
	if err := h.db().Model(&models.Collection{}).Where("created_by = ?", targetID).Pluck("id", &colIDs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load user collections"})
		return
	}
	var imagePaths []string
	if len(albumIDs) > 0 {
		if err := h.db().Model(&models.Image{}).Where("album_id IN ?", albumIDs).Pluck("path", &imagePaths).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load user images"})
			return
		}
	}

	delErr := h.db().Transaction(func(tx *gorm.DB) error {
		if len(albumIDs) > 0 {
			if err := tx.Where("album_id IN ?", albumIDs).Delete(&models.Image{}).Error; err != nil {
				return err
			}
			if err := tx.Where("id IN ?", albumIDs).Delete(&models.Album{}).Error; err != nil {
				return err
			}
			if err := tx.Where("item_type = ? AND item_id IN ?", "album", albumIDs).Delete(&models.CollectionItem{}).Error; err != nil {
				return err
			}
			// 被删除相册的逐个授权记录一并清理
			if err := tx.Where("album_id IN ?", albumIDs).Delete(&models.AlbumGrant{}).Error; err != nil {
				return err
			}
		}
		// 该用户在他人相册上获得的授权随之失效
		if err := tx.Where("user_id = ?", targetID).Delete(&models.AlbumGrant{}).Error; err != nil {
			return err
		}
		if len(colIDs) > 0 {
			if err := tx.Where("collection_id IN ?", colIDs).Delete(&models.CollectionItem{}).Error; err != nil {
				return err
			}
			if err := tx.Where("item_type = ? AND item_id IN ?", "collection", colIDs).Delete(&models.CollectionItem{}).Error; err != nil {
				return err
			}
			if err := tx.Where("id IN ?", colIDs).Delete(&models.Collection{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Delete(&models.User{}, "id = ?", targetID).Error; err != nil {
			return err
		}
		return nil
	})
	if delErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete user"})
		return
	}

	// 事务提交成功后清理磁盘文件（尽力而为，失败仅跳过）
	for _, p := range imagePaths {
		_ = os.Remove(filepath.Join(h.UploadDir, p))
		_ = os.Remove(thumbPath(h.UploadDir, filepath.Base(p)))
	}

	c.JSON(http.StatusOK, gin.H{"message": "User deleted"})
}

func defaultString(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
