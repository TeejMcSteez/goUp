# Frontend is prebuilt (CI artifact or local `pnpm build`) into server/static
# and copied in with the build context below.

# ---- Stage 1: Build Go binary (native toolchain, cross-compiled output) ----
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS builder
ARG TARGETOS
ARG TARGETARCH
WORKDIR /build
RUN GOTOOLCHAIN=auto go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN test -f server/static/index.html || (echo "server/static missing: run 'cd frontend && pnpm build' first" && exit 1)
RUN cd db && sqlc generate
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -ldflags="-s -w -X goUp/utils.Version=${VERSION}" -o /goUp . && \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -ldflags="-s -w" -o /recover ./cmd/recover


# ---- Stage 2: Minimal runtime ----
FROM alpine:3.25
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /goUp /app/goUp
COPY --from=builder /recover /app/recover
RUN mkdir -p /app/config /app/data
VOLUME ["/app/config"]
VOLUME ["/app/data"]
EXPOSE 8101
ENTRYPOINT ["/app/goUp"]
CMD ["-config", "/app/config/services.yml"]
