# syntax=docker/dockerfile:1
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
COPY migrations/*.sql ./migrations/

ENV HTTP_ADDR=:8080 \
    STORAGE_DIR=/app/storage/files

USER 10001:10001
EXPOSE 8080
CMD ["chat"]
