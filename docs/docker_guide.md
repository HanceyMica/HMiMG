# HMiMG Docker 部署（单服务）

`monolith` 分支采用**单服务**部署：前端构建产物打包进后端镜像，由后端同源托管。页面和 `/api` 在同一个端口，不需要单独的前端容器或 Web 服务器。

- 镜像：`hmimg`（前端 + 后端，容器内端口 9108）
- `docker-compose.yml` 启动两个容器：`db`（MySQL 8.0）和 `hmimg`
- 访问地址：`http://<主机>:9108`

---

## 1. 准备环境变量（必须）

在**项目根目录**执行：

```bash
cp .env.example .env
```

编辑 `.env`，填入以下必填项：

- `DB_PASSWORD`：数据库口令
- `DB_ROOT_PASSWORD`：数据库 root 口令
- `JWT_SECRET`：登录令牌签名密钥，至少 16 个字符，建议 64 位随机字符串。更换后所有已登录用户需要重新登录

其余选项留空即使用默认值。

---

## 2. 构建并启动

在项目根目录执行：

```bash
docker compose up -d --build
```

首次构建需要编译前端和后端，耗时取决于网络。启动后访问 `http://localhost:9108`。

因为数据库连接已通过环境变量注入，安装向导会从"管理员账号"这一步开始：

1. 设置管理员用户名和密码（密码至少 8 位）
2. 站点设置（标题 / 默认语言 / 最大用户数 / 是否开放注册）

安装完成后向导自动锁定，重新登录即可使用。

---

## 3. 数据持久化

`docker-compose.yml` 默认启用两个数据卷：

- `hmimg_mysql`：数据库数据
- `hmimg_uploads`：上传的图片和缩略图（容器内 `/app/uploads`）

容器重建或升级镜像不会丢失数据。安装锁 `uploads/.installed.lock` 也在上传卷中，升级后不会重新弹出安装向导。

---

## 4. 从旧版（前端独立容器）升级

旧版的 `docker-compose.yml` 包含 `db`、`server`、`client` 三个容器，前端通过 9109 端口访问。升级步骤：

1. 用新代码构建镜像：

   ```bash
   docker compose build
   ```

2. **调整上传目录的属主（只需一次）。** 新镜像以非 root 用户 `app` 运行，而旧容器以 root 写入上传卷，不调整的话新容器会因目录不可写而启动失败：

   ```bash
   docker compose run --rm --no-deps --user root --entrypoint sh hmimg -c "chown -R app:app /app/uploads"
   ```

3. 启动并移除不再使用的旧容器：

   ```bash
   docker compose up -d --remove-obsolete
   ```

升级后请通过 **9108** 端口访问；9109 端口不再使用。原有的 `hmimg_mysql` 和 `hmimg_uploads` 数据卷继续沿用，数据不变。

---

## 5. 常见问题

### 5.1 容器启动后立即退出，日志显示 `Upload directory is not writable`

上传卷的属主不是容器内的运行用户。执行第 4 节第 2 步的命令调整属主后重新启动。

### 5.2 页面能打开，但登录或加载图片失败

- 查看日志：`docker compose logs -f hmimg`
- 确认访问的是 9108 端口。前端按同源方式请求 `/api`，不需要另行配置接口地址
- 如果前面有反向代理，确认 `/` 和 `/api` 都转发到了同一个端口

### 5.3 上传失败

后端默认限制：

- 单次最多 20 个文件
- 仅允许 JPEG、PNG、GIF、WebP，且按文件内容校验，改扩展名无效
- 单次请求体最大 200MB（`MAX_UPLOAD_BYTES`）

通过反向代理上传大文件时，代理的请求体上限不能低于该值。

### 5.4 注册入口不显示

登录页根据 `GET /api/settings/public` 返回的 `allow_registration` 决定是否显示注册入口，可在后台的站点设置中修改。

---

## 6. 生产部署建议

- 使用 Nginx、Caddy 等反向代理对外提供一个域名，将全部请求转发到 `9108` 这一个端口
- 开启 HTTPS
- 服务端位于反向代理之后时，在 `.env` 中设置 `TRUST_PROXY=true`，否则限流会把所有请求识别为同一个来源
- 设置强随机 `JWT_SECRET`、`DB_PASSWORD`、`DB_ROOT_PASSWORD`
- 不需要对外访问时，不要把 9108 端口直接暴露到公网
