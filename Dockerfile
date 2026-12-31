FROM golang:1.26-bookworm AS builder
WORKDIR /build
COPY go.mod go.sum ./
COPY vendor/ vendor/
COPY *.go ./
COPY web/ web/
RUN --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=1 GOMAXPROCS=4 go build -mod=vendor -buildvcs=false -trimpath -buildmode=c-shared -ldflags="-s -w" -o /out/muse-pool-v1.2.0.so .
FROM scratch
COPY --from=builder /out/muse-pool-v1.2.0.so /muse-pool-v1.2.0.so
