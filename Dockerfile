# Multi-stage Dockerfile for Open-Source Grexie Recall (recalld)
# Runs 100% standalone & free with embedded Apple-like Local Web Memory Studio + MCP Server.
FROM node:20-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json* ./
RUN npm ci || npm install
COPY web/ ./
RUN npm run build

FROM golang:1.21-alpine AS go-builder
WORKDIR /src
RUN apk add --no-cache git ca-certificates
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web-builder /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/recalld ./cmd/recalld && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/recall ./cmd/recall

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata ffmpeg poppler-utils wget openssh-client && adduser -D -u 10001 recall
COPY --from=go-builder /out/recalld /usr/local/bin/recalld
COPY --from=go-builder /out/recall /usr/local/bin/recall
USER recall
VOLUME ["/data"]
EXPOSE 7420
HEALTHCHECK --interval=30s --timeout=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1:7420/healthz >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/recalld"]
CMD ["serve", "--data-dir", "/data", "--db-path", "/data/db", "--blobs-dir", "/data/blobs", "--mcp-addr", "0.0.0.0:7420"]
