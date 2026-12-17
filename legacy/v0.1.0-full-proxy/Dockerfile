FROM golang:1.23-alpine AS builder
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w' -o /out/request-audit ./cmd/server

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata wget \
    && addgroup -S -g 10001 audit \
    && adduser -S -D -H -u 10001 -G audit audit \
    && mkdir -p /data && chown -R audit:audit /data
WORKDIR /app
COPY --from=builder /out/request-audit /usr/local/bin/request-audit
USER 10001:10001
VOLUME ["/data"]
EXPOSE 7861 7862
ENTRYPOINT ["/usr/local/bin/request-audit"]
