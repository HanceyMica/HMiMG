# HMiMG 后端 API 文档

基础 URL: `/api`

除登录/注册/公开设置外，所有接口都需要在 Header 中携带有效的 JWT Token。
Header 格式: `Authorization: Bearer <token>`

通用错误响应：
```json
{ "error": "..." }
```

## 安装向导 (Installer)

安装向导接口仅在安装完成前可用，完成后统一返回 `404`。未安装期间，其余全部 `/api/*` 接口返回 `503`。完整路径（均在 `/api` 基础路径下）：`/api/install/status`、`/api/install/database`、`/api/install/admin`、`/api/install/site`。

### 获取安装状态
- **URL**: `/install/status`
- **方法**: `GET`
- **响应**:
  ```json
  {
    "installed": false,
    "has_db": false,
    "db_error": "",
    "step": "",
    "version": "1.0.0",
    "upload_writable": true
  }
  ```
- **说明**: `step` 为安装进度：`""`（未配置数据库）→ `database`（已建表）→ `admin`（已建管理员）→ `done`。

### 配置数据库
- **URL**: `/install/database`
- **方法**: `POST`
- **请求体**:
  ```json
  {
    "driver": "mysql",  // 或 "postgres"
    "host": "127.0.0.1",
    "port": 3306,
    "user": "hmimg",
    "password": "...",
    "name": "hmimg_db",
    "test_only": false  // true 表示仅测试连接
  }
  ```
- **说明**: 非测试模式下成功后，连接信息写回 `.env`，通过 AutoMigrate 建表，数据库连接进程内即时生效（无需重启）。

### 创建管理员账号
- **URL**: `/install/admin`
- **方法**: `POST`
- **请求体**:
  ```json
  { "username": "admin", "password": "至少8位", "email": "", "phone": "" }
  ```
- **说明**: 需要 `step=database`。不再有默认 admin/admin 账号。

### 站点设置并锁定安装
- **URL**: `/install/site`
- **方法**: `POST`
- **请求体**:
  ```json
  { "website_title": "HMiMG", "default_language": "zh", "max_users": 100, "allow_registration": false }
  ```
- **说明**: 需要 `step=admin`。写入 `installed=true` 后安装向导永久锁定。

## 认证 (Authentication)

### 登录 (Login)
- **URL**: `/login`
- **方法**: `POST`
- **请求体**:
  ```json
  {
    "username": "admin",
    "password": "password"
  }
  ```
- **响应**:
  ```json
  {
    "token": "jwt_token_string",
    "user": { "id": 1, "username": "admin", "role": "admin" }
  }
  ```

### 注册 (Register)
- **URL**: `/register`
- **方法**: `POST`
- **请求体**:
  ```json
  {
    "username": "user",
    "password": "password",
    "email": "user@example.com",
    "phone": "1234567890"
  }
  ```
- **响应**:
  ```json
  { "message": "Registered successfully" }
  ```

### 更新管理员资料 (Update Admin Profile)
- **URL**: `/admin/update`
- **方法**: `PUT`
- **Header**: `Authorization: Bearer <token>`
- **请求体** (可选字段):
  ```json
  {
    "username": "newadmin",
    "email": "new@example.com",
    "phone": "+1234567890",
    "oldPassword": "currentPassword",
    "password": "newPassword"
  }
  ```
- **响应**:
  ```json
  { "message": "Profile updated successfully", "passwordChanged": true }
  ```

---

## 公开设置 (Public Settings) - 无需登录

### 获取公开设置
- **URL**: `/settings/public`
- **方法**: `GET`
- **响应**:
  ```json
  {
    "allow_registration": true,
    "website_title": "HMiMG",
    "default_language": "zh"
  }
  ```

## 相册 (Albums)

相册对象包含 `visibility` 字段（默认 `private`）和 `can_upload` 字段（当前用户能否向该相册上传）。`visibility` 决定其他登录用户对相册的访问级别：

| `visibility` | 说明 | 其他登录用户能否上传 | 其他登录用户能否查看相册内图片 |
|---|---|---|---|
| `shared` | 共享相册 | 可以 | 可以看到全部图片 |
| `dropbox` | 公开隐私相册 | 仅被逐个授权的用户可以 | 只能看到自己上传的图片；未授权用户看不到该相册 |
| `private` | 全隐私相册 | 不可以 | 不可见（相册本身也不可见） |

相册属主与管理员对所有相册拥有完整权限；任何级别都不允许其他用户修改或删除相册本身。图片的修改/删除权限独立于相册可见性：仅上传者、相册属主与管理员可操作。

`dropbox` 相册需要管理员逐个授权普通用户（见[相册授权](#相册授权仅管理员)）。未获授权的用户看不到该相册、不能上传；撤销授权立即生效。

### 获取所有相册
- **URL**: `/albums`
- **方法**: `GET`
- **响应**: 相册对象数组。管理员返回全部相册；普通用户返回自己创建的相册、共享相册，以及已获授权的公开隐私相册。

### 获取单个相册
- **URL**: `/albums/:id`
- **方法**: `GET`
- **响应**: 相册对象。

### 创建相册
- **URL**: `/albums`
- **方法**: `POST`
- **请求体**:
  ```json
  {
    "name": "My Trip",
    "description": "Photos from 2024"
  }
  ```
- **响应**:
  ```json
  { "id": 1, "name": "My Trip", "description": "..." }
  ```

### 更新相册
- **URL**: `/albums/:id`
- **方法**: `PUT`
- **请求体**（字段均可选，未提供的保持原值）:
  ```json
  {
    "name": "Updated Name",
    "description": "Updated Description",
    "visibility": "shared"
  }
  ```
- **权限**: 创建者与管理员可修改名称、描述；`visibility`（`shared` / `dropbox` / `private`，非法取值返回 400）仅管理员可修改，其他用户传入时返回 403。
- **响应**:
  ```json
  { "message": "Album updated", "id": "1" }
  ```

### 相册授权（仅管理员）
授权用于把 `dropbox` 相册的上传权限逐个授予普通用户。三个接口对非管理员返回 403；相册不是 `dropbox` 时返回 400。

- **查看授权列表** — `GET /albums/:id/grants` → `[ { "user_id": 2, "username": "alice", "created_at": "..." } ]`
- **添加授权** — `POST /albums/:id/grants`，请求体 `{ "user_id": 2 }` → `{ "user_id": 2, "username": "alice" }`。用户不存在返回 404；对管理员或相册属主授权返回 400（他们本就拥有全部权限）。重复授权幂等。
- **撤销授权** — `DELETE /albums/:id/grants/:userId` → `{ "ok": true }`

相册或用户被删除时，相关授权记录自动清理。

### 删除相册
- **URL**: `/albums/:id`
- **方法**: `DELETE`
- **响应**:
  ```json
  { "message": "Album deleted" }
  ```

---

## 合集 (Collections)

### 获取所有合集
- **URL**: `/collections`
- **方法**: `GET`
- **响应**: 合集对象数组。

### 获取单个合集
- **URL**: `/collections/:id`
- **方法**: `GET`
- **响应**: 合集对象，包含 `children` 数组（子相册或子合集）。

### 创建合集
- **URL**: `/collections`
- **方法**: `POST`
- **请求体**:
  ```json
  {
    "name": "My Portfolio",
    "description": "Best works"
  }
  ```
- **响应**:
  ```json
  { "id": 1, "name": "My Portfolio", ... }
  ```

### 更新合集
- **URL**: `/collections/:id`
- **方法**: `PUT`
- **请求体**:
  ```json
  { "name": "New Name", "description": "..." }
  ```
- **响应**:
  ```json
  { "message": "Collection updated", "id": "1" }
  ```

### 删除合集
- **URL**: `/collections/:id`
- **方法**: `DELETE`
- **响应**:
  ```json
  { "message": "Collection deleted" }
  ```

### 向合集添加项目
- **URL**: `/collections/add`
- **方法**: `POST`
- **请求体**:
  ```json
  {
    "collectionId": 1,
    "itemType": "album",  // 或 "collection"
    "itemId": 2            // 要添加的相册或合集 ID（推荐）
  }
  ```
- **说明**：
  - 通过 `itemId`（推荐）或旧版 `itemName` 标识被添加项。
  - 需要对目标合集和被添加项拥有所有权（或为管理员）。
- **响应**:
  ```json
  { "message": "Added successfully" }
  ```

### 从合集中获取随机图片
- **URL**: `/collections/:id/random`
- **方法**: `GET`
- **查询参数**: `?type=json` (默认) 或 `?type=redirect`
  - `type=json`: 返回图片对象的元数据 JSON。
  - `type=redirect`: 直接重定向 (302) 到图片文件的 URL。
- **注意**：
  - 该接口需要鉴权。由于 `<img>` 标签默认无法携带 `Authorization` Header，因此不建议直接使用 `type=redirect` 作为公开外链。
- **响应** (type=json):
  ```json
  {
    "id": 5,
    "filename": "1738021356789-123456.jpg",
    "original_name": "photo.jpg",
    ...
  }
  ```

---

## 图片 (Images)

### 上传图片
- **URL**: `/upload`
- **方法**: `POST`
- **Content-Type**: `multipart/form-data`
- **请求体**:
  - `images`: 文件 (二进制)
  - `albumId`: 目标相册 ID
- **说明**：
  - 单次请求最多上传 20 个文件。
  - 允许的 MIME 类型：`image/jpeg`、`image/png`、`image/gif`、`image/webp`。
  - 文件逐个处理，失败文件会记录在 `failures` 中，其余文件正常上传。
- **响应**:
  ```json
  { "ids": [1, 2], "count": 2, "failures": [] }
  ```

### 获取图片列表
- **URL**: `/images`
- **方法**: `GET`
- **查询参数**:
  - `?albumId=1` (可选过滤)
  - `?page=1&pageSize=50` (分页；`pageSize` 最大 200)
- **响应**:
  ```json
  { "items": [ /* 图片对象 */ ], "total": 120, "page": 1, "pageSize": 50 }
  ```

### 获取图片详情
- **URL**: `/images/:id`
- **方法**: `GET`
- **响应**: 图片对象及元数据。

### 更新图片
- **URL**: `/images/:id`
- **方法**: `PUT`
- **请求体**:
  ```json
  { "original_name": "新名称" }
  ```
- **说明**：需要为上传者本人或管理员。
- **响应**：更新后的图片对象。

### 删除图片
- **URL**: `/images/:id`
- **方法**: `DELETE`
- **说明**：需要为上传者本人或管理员。删除文件及数据库记录；若为相册封面则自动更新封面。
- **响应**:
  ```json
  { "message": "Image deleted" }
  ```

---

## 用户 (Users) - 仅限管理员

### 获取用户列表
- **URL**: `/admin/users`
- **方法**: `GET`
- **响应**: 用户对象数组（`id`、`username`、`email`、`phone`、`role`、`created_at`）。

### 更新用户角色
- **URL**: `/admin/users/:id/role`
- **方法**: `PUT`
- **请求体**:
  ```json
  { "role": "admin" }  // 或 "user"
  ```
- **说明**：不能修改自己的角色；不能降级最后一名管理员。
- **响应**:
  ```json
  { "message": "Role updated" }
  ```

### 删除用户
- **URL**: `/admin/users/:id`
- **方法**: `DELETE`
- **说明**：不能删除自己的账号；不能删除最后一名管理员。
- **响应**:
  ```json
  { "message": "User deleted" }
  ```

---

## 设置 (Settings) - 仅限管理员

### 获取设置
- **URL**: `/settings`
- **方法**: `GET`
- **响应**:
  ```json
  { "allow_registration": "true", "max_users": "100", "website_title": "HMiMG" }
  ```

### 更新设置
- **URL**: `/settings`
- **方法**: `PUT`
- **请求体**:
  ```json
  { "allow_registration": "false", "max_users": "50", "website_title": "HMiMG" }
  ```
- **响应**:
  ```json
  { "message": "Settings updated" }
  ```
