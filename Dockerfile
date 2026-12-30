# Frontend packages are used during the build only.
FROM node:24-bookworm-slim AS frontend
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27-bookworm AS builder
WORKDIR /src
COPY go.mod ./
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=frontend /src/web/dist/ ./internal/webui/dist/
RUN CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o /out/backupctl ./cmd/backupctl

FROM debian:bookworm-slim AS runtime
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tar gzip bash rclone tzdata \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY --from=builder /out/backupctl /app/backupctl
COPY VERSION /app/VERSION
ENV BACKUP_MANAGER_ROOT=/data/config \
    BACKUP_MANAGER_BACKUP_DIR=/data/backups \
    BACKUP_MANAGER_SCHEDULE_BACKEND=internal \
    RCLONE_CONFIG=/data/rclone/rclone.conf \
    TZ=Etc/UTC
RUN mkdir -p /data/config /data/backups /data/rclone /source \
    && chmod 700 /data/config /data/backups /data/rclone
EXPOSE 8787
ENTRYPOINT ["/app/backupctl"]
CMD ["web", "--listen", "0.0.0.0:8787"]
