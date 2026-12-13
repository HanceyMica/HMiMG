# 将 HMiMG 打包为 Docker Image（并用 docker compose 运行）

本项目由两部分组成：
- `server-go/`：Go 后端 API（默认端口 9108）
- `client-vuetify/`：Vue 3 + Vuetify 前端（默认端口 9109）

以下步骤会：
- 构建两个镜像：`hmimg-server` 与 `hmimg-client`
- 通过 `docker-compose.yml` 一键启动：MySQL + 后端 + 前端

---

## 1. 准备 Docker 文件（已提供）

仓库中已包含：
- `server-go/Dockerfile`
- `client-vuetify/Dockerfile`
- `docker-compose.yml`

---

## 2. 准备环境变量（必须）

在**项目根目录**执行：

```bash
cp .env.example .env
```

编辑 `.env`，填入以下必填项：

- `DB_PASSWORD`：数据库口令
- `DB_ROOT_PASSWORD`：数据库 root 口令
- `JWT_SECRET`：登录令牌签名密钥，至少 16 个字符，建议 64 位随机字符串

`docker-compose.yml` 会读取这个文件：数据库容器用它创建库和账号，后端容器用它连接数据库。安装向导检测到数据库已配置，会自动跳过数据库这一步。

---

## 3. 启动（docker compose）

在项目根目录执行：

```bash
docker compose up -d --build
```

启动后：
- 前端：`http://localhost:9109`
- 后端：`http://localhost:9108`（API 前缀：`/api`）

首次启动后访问前端会自动进入安装向导（前端路由 `/install`，调用后端接口均在 `/api/install/*` 下）：
1. 环境检查
2. 数据库配置（compose 已通过环境变量注入数据库连接，向导会自动跳过此步）
3. 设置管理员账号（自定义用户名/密码，密码至少 8 位）
4. 站点设置（标题/默认语言/最大用户数/是否开放注册）

安装完成后向导自动锁定，重新登录即可使用。

---

## 4. 配置前端 API 地址（VITE_API_URL）

前端通过 `VITE_API_URL` 指定后端 API 地址，该地址在构建时写进前端产物。

本仓库提供的 `docker-compose.yml` 默认构建参数为：
- `http://localhost:9108/api`

这个默认值只适用于在本机浏览器中打开。部署在服务器上并通过域名或 IP 访问时，浏览器会去连接访问者自己电脑上的 9108 端口，登录和加载图片都会失败，必须改成后端的实际地址，例如：
- `http://<服务器 IP>:9108/api`
- 使用反向代理并让 `/api` 指向后端时：`https://你的域名/api`

修改方式：
1. 打开项目根目录的 `.env`，设置 `VITE_API_URL`
2. 重新构建前端：

```bash
docker compose up -d --build
```

修改后需要在浏览器中强制刷新（Ctrl+F5），避免加载到旧的前端文件。

---

## 5. 数据持久化（强烈建议）

`docker-compose.yml` 已默认启用数据卷：
- `hmimg_mysql`：MySQL 数据目录持久化
- `hmimg_uploads`：后端上传目录持久化（容器内 `/app/uploads`）

这意味着即使容器重建：
- 数据库数据不会丢
- 已上传图片不会丢

安装锁 `uploads/.installed.lock` 同样保存在上传卷中，升级后不会重新弹出安装向导。

---

## 6. 从旧版升级：调整上传目录属主

当前的后端镜像以非 root 用户 `app` 运行，而旧版容器以 root 身份写入上传卷。沿用旧数据卷直接升级，后端会因目录不可写而启动失败。升级步骤：

1. 用新代码构建镜像：

   ```bash
   docker compose build
   ```

2. 调整上传目录的属主（只需一次）：

   ```bash
   docker compose run --rm --no-deps --user root --entrypoint sh hmimg -c "chown -R app:app /app/uploads"
   ```

3. 启动：

   ```bash
   docker compose up -d --remove-obsolete
   ```

原有的 `hmimg_mysql` 和 `hmimg_uploads` 数据卷继续沿用，数据不变。

---

## 7. 常见问题

### 7.1 前端打不开 / 前端请求 API 失败
- 在浏览器中按 F12 打开控制台，查看请求发到了哪个地址；如果指向 `localhost:9108` 而你是在远程访问，请按第 4 节修改 `VITE_API_URL`
- 检查容器状态：`docker compose ps`
- 检查后端日志：`docker compose logs -f hmimg`

### 7.2 后端容器启动后立即退出，日志显示 `Upload directory is not writable`
上传卷的属主不是容器内的运行用户。按第 6 节调整属主后重新启动。

### 7.3 注册按钮显示/隐藏不符合预期
登录页会请求：
- `GET /api/settings/public`
返回字段 `allow_registration` 会控制是否显示注册入口。

### 7.4 上传失败
当前后端限制：
- 单次最多 20 个文件
- 仅允许 `jpeg/png/gif/webp`，且按文件内容校验，只改扩展名无效
- 单次请求体最大 200MB（`MAX_UPLOAD_BYTES`）

同时检查上传目录卷是否可写（见 7.2）。

---

## 8. 生产部署建议（可选）

生产环境推荐：
- 使用反向代理（Nginx/Caddy/Traefik）统一暴露一个域名
- `/` 代理到前端（9109）
- `/api` 代理到后端（9108）
- 开启 HTTPS
- 设置强 `JWT_SECRET`
