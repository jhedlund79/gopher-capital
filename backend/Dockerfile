# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -tags timetzdata -trimpath -ldflags "-s -w -X github.com/jhedlund79/gopher-capital/backend/internal/app.Version=${VERSION}" -o /out/server ./cmd/server

FROM alpine:3
# alpine ships busybox wget (used by HEALTHCHECK) and a CA bundle; tzdata is embedded in the binary.
RUN adduser -D -u 10001 app && mkdir -p /data && chown app /data
USER app
COPY --from=build /out/server /usr/local/bin/server
# Inside the container we must listen on all interfaces; docker-compose
# publishes the port on 127.0.0.1 only.
ENV APP_HOST=0.0.0.0 APP_PORT=8080 DATABASE_PATH=/data/gopher-capital.db
EXPOSE 8080
VOLUME ["/data"]
HEALTHCHECK --interval=15s --timeout=3s --retries=3 CMD wget -qO- http://127.0.0.1:8080/api/v1/health >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/server", "-env-file", ""]
