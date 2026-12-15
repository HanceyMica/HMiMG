package middleware

import (
	"net/http"
	"strings"

	"hmimg-server-go/internal/auth"
	"hmimg-server-go/internal/config"
	"hmimg-server-go/internal/dbstate"
	"hmimg-server-go/internal/models"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Gin Context 中存储用户信息的键名常量
// 用于在请求生命周期内传递已认证用户的信息
const (
	ContextUserIDKey   = "user_id"  // 用户ID（uint32 类型）
	ContextUsernameKey = "username" // 用户名（string 类型）
	ContextRoleKey     = "role"     // 用户角色（string 类型，admin 或 user）
)

// RequireAuth 认证中间件
// 验证请求头中的 JWT 令牌，确保用户已登录
// 验证通过后，将用户信息（ID、用户名、角色）存入 Gin Context，供后续处理器使用
//
// 使用方式：router.Use(middleware.RequireAuth(cfg))
//
// 参数：
//   - cfg: 应用配置对象，包含 JWT 签名密钥
//
// 返回值：
//   - gin.HandlerFunc: Gin 中间件处理函数
func RequireAuth(cfg config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		// 从请求头获取 Authorization 字段
		header := c.GetHeader("Authorization")

		// 验证 Authorization 头存在且格式为 "Bearer <token>"
		if header == "" || !strings.HasPrefix(header, "Bearer ") {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			return
		}

		// 提取令牌字符串（去除 "Bearer " 前缀）
		tokenString := strings.TrimPrefix(header, "Bearer ")

		// 解析并验证 JWT 令牌
		claims, err := auth.ParseToken(tokenString, cfg.JWTSecret)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			return
		}

		// 与数据库比对：令牌版本号不一致（改密/改角色）或用户已删除时令牌失效
		db := dbstate.DB()
		if db == nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "Not installed"})
			return
		}
		var user models.User
		if err := db.First(&user, "id = ?", claims.ID).Error; err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			return
		}
		if user.TokenVersion != claims.TokenVersion {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			return
		}

		// 将数据库中的权威用户信息存入 Gin Context，供后续处理器使用
		c.Set(ContextUserIDKey, user.ID)
		c.Set(ContextUsernameKey, user.Username)
		c.Set(ContextRoleKey, user.Role)

		// 调用后续处理器
		c.Next()
	}
}

// OptionalAuth 可选认证中间件
// 解析请求头或 cookie 中的令牌，验证通过后写入 Context；未携带或无效时不拦截
// 用于静态文件接口：默认匿名放行，开启 FILES_REQUIRE_AUTH 后强制校验
func OptionalAuth(cfg config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		tokenString := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		if tokenString == "" {
			if v, err := c.Cookie("token"); err == nil && v != "" {
				tokenString = v
			}
		}
		if tokenString == "" {
			c.Next()
			return
		}
		claims, err := auth.ParseToken(tokenString, cfg.JWTSecret)
		if err != nil {
			c.Next()
			return
		}
		db := dbstate.DB()
		if db == nil {
			c.Next()
			return
		}
		var user models.User
		if err := db.First(&user, "id = ?", claims.ID).Error; err != nil || user.TokenVersion != claims.TokenVersion {
			c.Next()
			return
		}
		c.Set(ContextUserIDKey, user.ID)
		c.Set(ContextRoleKey, user.Role)
		c.Next()
	}
}

// CtxUser 从 Context 中提取已认证用户（未认证时返回零值与 false）
func CtxUser(c *gin.Context) (userID uint32, role string, ok bool) {
	idAny, _ := c.Get(ContextUserIDKey)
	roleAny, _ := c.Get(ContextRoleKey)
	userID, ok = idAny.(uint32)
	if !ok || userID == 0 {
		return 0, "", false
	}
	role, _ = roleAny.(string)
	return userID, role, true
}

// CtxRole 返回当前用户角色（未认证时为空串）
func CtxRole(c *gin.Context) string {
	roleAny, _ := c.Get(ContextRoleKey)
	role, _ := roleAny.(string)
	return role
}

// VisibleImageSubquery 返回当前用户可见图片的过滤条件
// 管理员可见全部；普通用户按相册可见性区分：
//   - 自己相册内的图片、共享相册内的图片：全部可见
//   - 公开隐私相册内的图片：仅可见自己上传的
//   - 全隐私相册（他人的）：不可见，即使图片是自己早先上传的
//
// 修改/删除权限另由处理器判断
func VisibleImageSubquery(db *gorm.DB, userID uint32, role string) *gorm.DB {
	if role == "admin" {
		return db
	}
	return db.Where(
		"(album_id IN (SELECT id FROM hmimg_albums WHERE created_by = ? OR visibility = ?)"+
			" OR (uploaded_by = ? AND album_id IN (SELECT id FROM hmimg_albums WHERE visibility <> ?)))",
		userID, models.AlbumVisibilityShared,
		userID, models.AlbumVisibilityPrivate,
	)
}

// RequireAdmin 管理员权限中间件
// 确保已认证用户的角色为 admin
// 通常与 RequireAuth 配合使用，先验证登录再验证权限
//
// 使用方式：router.GET("/admin", middleware.RequireAuth(cfg), middleware.RequireAdmin(), adminHandler)
//
// 返回值：
//   - gin.HandlerFunc: Gin 中间件处理函数
func RequireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 从 Context 中获取用户角色
		role, _ := c.Get(ContextRoleKey)

		// 验证角色是否为 admin
		if roleStr, ok := role.(string); !ok || roleStr != "admin" {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "Access denied"})
			return
		}

		// 调用后续处理器
		c.Next()
	}
}
