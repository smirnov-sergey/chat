# syntax=docker/dockerfile:1
FROM node:24.24.0-bookworm-slim AS frontend-build

WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json frontend/.npmrc ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund

COPY frontend/ ./
RUN npm run build

FROM golang:1.26.12-bookworm AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/

RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -o /out/ ./cmd/chat ./cmd/migrate

FROM debian:bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && install -d -o 10001 -g 10001 /app/storage/files

WORKDIR /app
COPY --from=build /out/chat /out/migrate /usr/local/bin/
COPY --from=frontend-build /src/frontend/dist/ /app/frontend/
COPY migrations/*.sql ./migrations/

ENV HTTP_ADDR=:8080 \
    STORAGE_DIR=/app/storage/files \
    FRONTEND_DIR=/app/frontend

USER 10001:10001
EXPOSE 8080
CMD ["chat"]
