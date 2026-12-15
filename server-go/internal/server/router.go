package server

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"hmimg-server-go/internal/config"
	"hmimg-server-go/internal/dbstate"
	"hmimg-server-go/internal/handlers"
	"hmimg-server-go/internal/middleware"
	"hmimg-server-go/internal/ratelimit"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

// securityHeaders 为全部响应补充基础安全响应头
// 单服务部署时前端页面也由本服务提供，所以在此统一设置，不依赖反向代理
func securityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Next()
	}
}

// corsConfig 根据配置构建 CORS 规则
// 默认仅放行本地开发来源；CORS_ORIGINS 支持逗号分隔白名单，"*" 表示放行全部（不推荐）
func corsConfig(cfg config.Config) cors.Config {
	base := cors.Config{
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Authorization", "Content-Type"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: false,
		MaxAge:           12 * time.Hour,
	}
	if len(cfg.CORSOrigins) == 1 && cfg.CORSOrigins[0] == "*" {
		base.AllowAllOrigins = true
		return base
	}
	base.AllowOrigins = cfg.CORSOrigins
	return base
}

// NewRouter 构建全部路由
// /api/install/* 始终挂载（安装完成后接口内部返回 404）
// 其余 /api/* 经 requireInstalled 中间件：未安装时统一 503
func NewRouter(cfg config.Config) *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(securityHeaders())

	// 未部署于可信反向代理之后时，不信任 X-Forwarded-* 头，
	// ClientIP 直接取自 TCP 远端地址，防止限流被伪造头绕过
	if !cfg.TrustProxy {
		_ = r.SetTrustedProxies(nil)
	}

	r.Use(cors.New(corsConfig(cfg)))

	r.MaxMultipartMemory = 32 << 20

	// 登录接口 IP 限流：每 IP 每 5 分钟最多 10 次尝试
	loginIPLimiter := ratelimit.NewFixedWindow(10, 5*time.Minute)

	installHandler := handlers.InstallHandler{Cfg: cfg}
	// 安装接口限流：每 IP 每 5 分钟最多 30 次请求，限制未安装窗口期内的连接探测
	installLimiter := ratelimit.NewFixedWindow(30, 5*time.Minute)
	install := r.Group("/api/install")
	install.Use(middleware.IPRateLimit(installLimiter))
	{
		install.GET("/status", installHandler.Status)
		install.POST("/database", installHandler.Database)
		install.POST("/admin", installHandler.Admin)
		install.POST("/site", installHandler.Site)
	}

	api := r.Group("/api")
	api.Use(requireInstalled())
	{
		authHandler := handlers.NewAuthHandler(cfg)
		settingsHandler := handlers.SettingsHandler{}
		storageHandler := handlers.StorageHandler{
			Cfg:               cfg,
			UploadDir:         cfg.UploadDir,
			FilesRequireAuth:  cfg.FilesRequireAuth,
			KeepImageMetadata: cfg.KeepImageMetadata,
		}

		api.POST("/login", middleware.IPRateLimit(loginIPLimiter), authHandler.Login)
		api.POST("/register", authHandler.Register)

		api.GET("/settings/public", settingsHandler.GetPublic)
		// 文件路由挂可选认证：FILES_REQUIRE_AUTH 开启时按归属校验
		api.GET("/files/*path", middleware.OptionalAuth(cfg), storageHandler.GetUploadedFile)

		protected := api.Group("")
		protected.Use(middleware.RequireAuth(cfg))
		{
			protected.PUT("/admin/update", authHandler.UpdateProfile)
			protected.GET("/admin/users", middleware.RequireAdmin(), authHandler.ListUsers)
			protected.PUT("/admin/users/:id/role", middleware.RequireAdmin(), authHandler.UpdateUserRole)
			protected.DELETE("/admin/users/:id", middleware.RequireAdmin(), authHandler.DeleteUser)

			protected.GET("/settings", middleware.RequireAdmin(), settingsHandler.GetAll)
			protected.PUT("/settings", middleware.RequireAdmin(), settingsHandler.Update)

			protected.POST("/albums", storageHandler.CreateAlbum)
			protected.GET("/albums", storageHandler.GetAlbums)
			protected.GET("/albums/:id", storageHandler.GetAlbum)
			protected.PUT("/albums/:id", storageHandler.UpdateAlbum)
			protected.DELETE("/albums/:id", storageHandler.DeleteAlbum)
			// 公开隐私相册的逐个用户授权：仅管理员可查看、添加、撤销
			protected.GET("/albums/:id/grants", middleware.RequireAdmin(), storageHandler.GetAlbumGrants)
			protected.POST("/albums/:id/grants", middleware.RequireAdmin(), storageHandler.AddAlbumGrant)
			protected.DELETE("/albums/:id/grants/:userId", middleware.RequireAdmin(), storageHandler.RemoveAlbumGrant)

			protected.POST("/collections", storageHandler.CreateCollection)
			protected.GET("/collections", storageHandler.GetCollections)
			protected.GET("/collections/:id", storageHandler.GetCollection)
			protected.GET("/collections/:id/path", storageHandler.GetCollectionPath)
			protected.GET("/collections/:id/random", storageHandler.GetRandomFromCollection)
			protected.PUT("/collections/:id", storageHandler.UpdateCollection)
			protected.DELETE("/collections/:id", storageHandler.DeleteCollection)
			// 从合集中移除条目（不删除条目本身）
			protected.DELETE("/collections/:id/items/:type/:itemId", storageHandler.RemoveFromCollection)
			protected.POST("/collections/add", storageHandler.AddToCollection)

			protected.POST("/upload", middleware.MaxBody(cfg.MaxUploadBytes), storageHandler.UploadImages)
			protected.GET("/images", storageHandler.GetImages)
			protected.GET("/images/:id", storageHandler.GetImage)
			protected.PUT("/images/:id", storageHandler.UpdateImage)
			protected.DELETE("/images/:id", storageHandler.DeleteImage)
		}
	}

	r.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path

		// API 路径未命中路由：保持 JSON 404
		if strings.HasPrefix(path, "/api") {
			c.JSON(http.StatusNotFound, gin.H{"error": "Not found"})
			return
		}

		// 前后端不分离：托管前端静态文件（FRONTEND_DIR 配置时启用）
		if cfg.FrontendDir != "" {
			if serveStatic(c, cfg.FrontendDir, path) {
				return
			}
		}

		if path == "/" || path == "" {
			c.String(http.StatusOK, "HMiMG API Server")
			return
		}
		c.JSON(http.StatusNotFound, gin.H{"error": "Not found"})
	})

	return r
}

// serveStatic 从前端目录提供静态文件，未命中时回退 index.html（SPA 路由）
// 返回 false 表示目录不可用（按无前端处理）
func serveStatic(c *gin.Context, dir, urlPath string) bool {
	clean := filepath.Clean("/" + urlPath)
	full := filepath.Join(dir, clean)

	// 防路径穿越：解析后必须仍位于前端目录内（目录本身视为根路径）
	if full != dir && !strings.HasPrefix(full, dir+string(os.PathSeparator)) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Not found"})
		return true
	}

	if info, err := os.Stat(full); err == nil && !info.IsDir() {
		// 缓存判断按 URL 路径进行：filepath.Clean 在 Windows 上会输出反斜杠，不能用来比对 URL
		setStaticCacheHeaders(c, path.Clean("/"+urlPath))
		c.File(full)
		return true
	}

	index := filepath.Join(dir, "index.html")
	if _, err := os.Stat(index); err != nil {
		return false
	}
	// 入口页不能缓存，否则发版后浏览器会继续引用旧的资源文件
	c.Header("Cache-Control", "no-cache")
	c.File(index)
	return true
}

// setStaticCacheHeaders 设置前端静态文件的缓存策略：
// Vite 构建产物 assets/ 下的文件名带内容哈希，可以长期缓存；其余文件按默认行为处理
func setStaticCacheHeaders(c *gin.Context, urlPath string) {
	if strings.HasPrefix(urlPath, "/assets/") {
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
		return
	}
	if strings.HasSuffix(urlPath, "/index.html") {
		c.Header("Cache-Control", "no-cache")
	}
}

// requireInstalled 未安装时拦截全部业务接口
// 安装向导完成（dbstate.SetInstalled）后同进程立即放行，无需重启
// 数据库连接不可用时同样拦截，避免处理器在空连接上触发异常
func requireInstalled() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !dbstate.Installed() || dbstate.DB() == nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "Not installed"})
			return
		}
		c.Next()
	}
}
