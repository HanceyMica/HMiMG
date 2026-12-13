# syntax=docker/dockerfile:1

# 单服务镜像：前端构建产物打包进后端镜像，由后端同源托管（页面与 /api 同一端口）
# 构建上下文必须是仓库根目录：
#   docker build -f server-go/Dockerfile -t hmimg .

# ---------- 前端 ----------
FROM node:24-alpine AS frontend

WORKDIR /web

COPY client-vuetify/package*.json ./
# 按锁文件安装，保证构建可重复
RUN npm ci

COPY client-vuetify/ ./

# 单服务部署时页面与接口同源，前端固定请求相对路径 /api
ARG VITE_API_URL=/api
ENV VITE_API_URL=$VITE_API_URL

RUN npm run build

# ---------- 后端 ----------
FROM golang:1.26-alpine AS backend

WORKDIR /app

COPY server-go/go.mod server-go/go.sum ./
RUN go mod download

COPY server-go/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o main .

# ---------- 运行镜像 ----------
FROM alpine:3.22

# 以非 root 用户运行；上传目录归该用户所有，命名卷首次创建时会继承此属主
RUN addgroup -S app && adduser -S -G app -h /app app \
    && mkdir -p /app/uploads \
    && chown -R app:app /app

WORKDIR /app
COPY --from=backend /app/main .
COPY --from=frontend --chown=app:app /web/dist /app/frontend

# 后端从该目录托管前端；SPA 路由自动回退 index.html
ENV FRONTEND_DIR=/app/frontend

USER app

EXPOSE 9108

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:9108/ || exit 1

CMD ["./main"]
