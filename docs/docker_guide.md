# 将 HMiMG 打包为 Docker Image（并用 docker compose 运行）

本项目由两部分组成：
- `server-go/`：Go 后端 API（容器内端口 9108，仅监听服务器本机回环地址）
- `client-vuetify/`：Vue 3 + Vuetify 前端（端口 9109，并把 `/api` 请求转发给后端）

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
- 前端：`http://localhost:9109`（访问这个地址即可）
- 后端：`http://127.0.0.1:9108`（接口前缀 `/api`）。后端只监听服务器的本机回环地址，供前端容器转发接口请求，不需要对外开放

首次启动后访问前端会自动进入安装向导（前端路由 `/install`，调用后端接口均在 `/api/install/*` 下）：
1. 环境检查
2. 数据库配置（compose 已通过环境变量注入数据库连接，向导会自动跳过此步）
3. 设置管理员账号（自定义用户名/密码，密码至少 8 位）
4. 站点设置（标题/默认语言/最大用户数/是否开放注册）

安装完成后向导自动锁定，重新登录即可使用。

---

## 4. 接口地址（一般无需配置）

前端固定使用相对地址 `/api` 访问接口，前端容器（Nginx）收到 `/api` 请求后转发给后端容器。页面和接口来自同一个地址，因此：

- 通过服务器 IP 或域名访问时，不需要修改任何配置
- 更换域名或 IP 后，不需要重新构建前端
- 对外只需要开放前端的 `9109` 端口，后端的 `9108` 不需要开放
- 不需要配置 `CORS_ORIGINS`（同源访问不涉及跨域）

在防火墙或云服务器安全组中放行 `9109` 即可。生产环境建议在前面再加一层反向代理并开启 HTTPS，只需要把 `/` 转发到 `9109`。

### 4.1 可选：让浏览器直连后端

如果确实需要前后端分开访问（例如分别部署在不同的服务器上），可以让浏览器直接请求后端：

1. 打开项目根目录的 `.env`，设置后端的完整地址，例如 `VITE_API_URL=http://<服务器 IP>:9108/api`
2. 修改 `docker-compose.yml` 中后端的端口映射，把 `"127.0.0.1:9108:9108"` 改为 `"9108:9108"`，并在防火墙中放行 `9108`
3. 重新构建前端：

   ```bash
   docker compose up -d --build client
   ```

`VITE_API_URL` 在构建时写进前端产物，改动后必须重新构建，只重启容器不会生效。修改后在浏览器中强制刷新（Ctrl+F5），避免加载到旧的前端文件。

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
- 页面能打开但登录、加载图片失败：在浏览器中按 F12 打开控制台，查看 `/api` 请求的状态码
  - 返回 502：前端容器连不上后端容器。执行 `docker compose ps` 确认 `hmimg` 处于运行状态，再查看 `docker compose logs --tail 50 hmimg`
  - 返回 503：站点尚未完成安装，或后端正在连接数据库。完成安装向导，或查看后端日志
- 如果之前设置过 `VITE_API_URL`，请删除该项并重新构建前端（见第 4 节），让前端恢复为同源访问
- 检查容器状态：`docker compose ps`
- 检查后端日志：`docker compose logs -f hmimg`

在服务器本机上可以直接验证接口转发是否正常：

```bash
curl http://127.0.0.1:9109/api/install/status
```

返回包含 `"installed"` 的 JSON 即表示前端到后端的转发正常。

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
- `/` 代理到前端（9109）即可，`/api` 已由前端容器转发到后端（9108）
- 开启 HTTPS
- 设置强 `JWT_SECRET`
