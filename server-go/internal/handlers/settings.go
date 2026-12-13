package handlers

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"

	"hmimg-server-go/internal/dbstate"
	"hmimg-server-go/internal/models"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SettingsHandler 系统设置处理器
// 负责获取和更新系统配置项
type SettingsHandler struct{}

// db 获取当前数据库连接（来自 dbstate）
func (h SettingsHandler) db() *gorm.DB {
	return dbstate.DB()
}

// settingKeyCol 设置表的键列。列名 key 在部分数据库中是保留字，
// 交给方言按各自的规则加引号（MySQL 用反引号，PostgreSQL 用双引号）
var settingKeyCol = clause.Column{Name: "key"}

// GetPublic 获取公开的设置项（无需认证即可访问）
// 返回给客户端的设置，如网站标题、是否允许注册等
//
// GET /api/settings/public
// 响应示例：{"allow_registration": false, "website_title": "HMiMG", "default_language": "zh"}
func (h SettingsHandler) GetPublic(c *gin.Context) {
	var settings []models.Setting
	// 只查询公开的设置项
	if err := h.db().Where("? IN ?", settingKeyCol, []string{"allow_registration", "website_title", "default_language"}).Find(&settings).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load settings"})
		return
	}

	// 构建响应，添加默认值
	out := gin.H{
		"allow_registration": false, // 默认关闭注册
		"website_title":      "HMiMG",
		"default_language":   "zh",
	}

	// 覆盖默认值为数据库中的实际值
	for _, s := range settings {
		if s.Key == "allow_registration" {
			// 字符串 "true" 转换为布尔值
			out["allow_registration"] = s.Value == "true"
		}
		if s.Key == "website_title" && s.Value != "" {
			out["website_title"] = s.Value
		}
		if s.Key == "default_language" && s.Value != "" {
			out["default_language"] = s.Value
		}
	}
	c.JSON(http.StatusOK, out)
}

// adminSettingKeys 管理员可编辑的设置项
var adminSettingKeys = []string{"allow_registration", "max_users", "website_title", "default_language"}

// allowedLanguages 可选的默认界面语言（需与前端语言包一致）
var allowedLanguages = map[string]bool{"zh": true, "en": true, "ja": true}

// GetAll 获取管理员可编辑的设置项
// 安装状态等内部标志不对外返回
//
// GET /api/settings（需管理员认证）
// 响应示例：{"allow_registration": "false", "max_users": "3", "website_title": "HMiMG", "default_language": "zh"}
func (h SettingsHandler) GetAll(c *gin.Context) {
	var settings []models.Setting
	// 只查询对外可见的设置项
	if err := h.db().Where("? IN ?", settingKeyCol, adminSettingKeys).Find(&settings).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load settings"})
		return
	}

	// 将设置列表转换为 key-value Map，并补齐缺省值
	out := gin.H{
		"allow_registration": "false",
		"max_users":          "100",
		"website_title":      "HMiMG",
		"default_language":   "zh",
	}
	for _, s := range settings {
		out[s.Key] = s.Value
	}
	c.JSON(http.StatusOK, out)
}

// updateSettingsRequest 更新设置请求体结构
// 字段类型不固定：数值与布尔值可能以数字或字符串形式提交，统一解析后再校验
type updateSettingsRequest struct {
	MaxUsers          interface{} `json:"max_users"`          // 最大用户数
	AllowRegistration interface{} `json:"allow_registration"` // 是否允许注册（true/false）
	WebsiteTitle      interface{} `json:"website_title"`      // 网站标题
	DefaultLanguage   interface{} `json:"default_language"`   // 默认语言
}

// parseSettingInt 解析整数设置，兼容 JSON 数字与字符串两种写法
func parseSettingInt(v interface{}) (int, bool) {
	switch x := v.(type) {
	case float64:
		if x != math.Trunc(x) || x < math.MinInt32 || x > math.MaxInt32 {
			return 0, false
		}
		return int(x), true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		return n, err == nil
	case json.Number:
		n, err := x.Int64()
		return int(n), err == nil
	}
	return 0, false
}

// parseSettingBool 解析布尔设置，兼容 JSON 布尔值与 "true"/"false" 字符串
func parseSettingBool(v interface{}) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "1", "yes":
			return true, true
		case "false", "0", "no":
			return false, true
		}
	}
	return false, false
}

// parseSettingString 解析文本设置，去除首尾空白
func parseSettingString(v interface{}) (string, bool) {
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	return strings.TrimSpace(s), true
}

// Update 处理更新设置请求（需要管理员权限）
// 支持部分更新，只更新提供的字段。全部字段校验通过后才写入，避免写入一半
//
// PUT /api/settings（需管理员认证）
// 请求体：{"max_users": 10, "allow_registration": true, "website_title": "New Title", ...}
// 成功响应：{"message": "Settings updated"}
func (h SettingsHandler) Update(c *gin.Context) {
	var req updateSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}

	// 先完成全部校验，再统一写入
	updates := make(map[string]string)

	if req.MaxUsers != nil {
		n, ok := parseSettingInt(req.MaxUsers)
		if !ok || n < 1 || n > 100000 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "max_users must be an integer between 1 and 100000"})
			return
		}
		updates["max_users"] = strconv.Itoa(n)
	}

	if req.AllowRegistration != nil {
		b, ok := parseSettingBool(req.AllowRegistration)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "allow_registration must be true or false"})
			return
		}
		updates["allow_registration"] = strconv.FormatBool(b)
	}

	if req.WebsiteTitle != nil {
		title, ok := parseSettingString(req.WebsiteTitle)
		if !ok || title == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "website_title is required"})
			return
		}
		if len([]rune(title)) > 100 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "website_title must be at most 100 characters"})
			return
		}
		updates["website_title"] = title
	}

	if req.DefaultLanguage != nil {
		lang, ok := parseSettingString(req.DefaultLanguage)
		if !ok || !allowedLanguages[lang] {
			c.JSON(http.StatusBadRequest, gin.H{"error": "default_language must be one of zh, en, ja"})
			return
		}
		updates["default_language"] = lang
	}

	for _, key := range adminSettingKeys {
		value, provided := updates[key]
		if !provided {
			continue
		}
		if err := h.upsert(key, value); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update " + key})
			return
		}
	}

	c.JSON(http.StatusOK, gin.H{"message": "Settings updated"})
}

// upsert 插入或更新单个设置项
// 如果设置项已存在则更新，不存在则创建
func (h SettingsHandler) upsert(key, value string) error {
	var s models.Setting
	err := h.db().Where("? = ?", settingKeyCol, key).First(&s).Error
	if err != nil {
		// 记录不存在，创建新记录
		if err == gorm.ErrRecordNotFound {
			return h.db().Create(&models.Setting{Key: key, Value: value}).Error
		}
		return err
	}
	// 记录已存在，更新值
	return h.db().Model(&s).Update("value", value).Error
}
