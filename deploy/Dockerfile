# Build context: the repository root. Targets: server, migrate and web.

FROM golang:1.27.5-alpine3.25 AS build-server
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/cmd ./cmd
COPY server/internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/seed ./cmd/seed

# The goose binary is pinned here, and the test helpers of the server use the
# same version. The tags leave out the drivers of other databases.
FROM golang:1.27.5-alpine3.25 AS build-goose
RUN CGO_ENABLED=0 GOBIN=/out go install -trimpath -ldflags="-s -w" \
    -tags="no_clickhouse no_libsql no_mssql no_mysql no_sqlite3 no_vertica no_ydb" \
    github.com/pressly/goose/v3/cmd/goose@v3.30.2

FROM alpine:3.25.1 AS migrate
COPY --from=build-goose /out/goose /usr/local/bin/goose
COPY server/migrations /migrations
ENV GOOSE_MIGRATION_DIR=/migrations
USER 65532:65532
ENTRYPOINT ["goose"]
CMD ["up"]

FROM alpine:3.25.1 AS server
COPY --from=build-server /out/server /usr/local/bin/server
# Run by `make seed` only: an instance never runs it.
COPY --from=build-server /out/seed /usr/local/bin/seed
USER 65532:65532
# Exec form, so that SIGTERM reaches the server itself.
ENTRYPOINT ["/usr/local/bin/server"]

FROM node:26.15.1-alpine3.24 AS build-web
WORKDIR /src
COPY web/package.json web/package-lock.json ./
RUN npm ci --ignore-scripts
COPY web/index.html web/vite.config.ts web/tsconfig.json ./
COPY web/src ./src
RUN npm run build

# NGINX with the built application. compose.yaml mounts the configuration.
FROM nginx:1.30.9-alpine3.24 AS web
# The default pages of the base image.
RUN rm /usr/share/nginx/html/*
COPY --from=build-web /src/dist /usr/share/nginx/html
# The error pages, the same files that the server embeds, and their font.
COPY server/internal/redirect/pages /usr/share/nginx/errors
COPY web/src/assets/fonts/figtree-variable.woff2 /usr/share/nginx/errors/figtree.woff2
