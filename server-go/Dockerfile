FROM golang:1.26-alpine AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o main .

FROM alpine:3.22

# 以非 root 用户运行；上传目录归该用户所有，命名卷首次创建时会继承此属主
RUN addgroup -S app && adduser -S -G app -h /app app \
    && mkdir -p /app/uploads \
    && chown -R app:app /app

WORKDIR /app
COPY --from=builder /app/main .

USER app

EXPOSE 9108

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:9108/ || exit 1

CMD ["./main"]
