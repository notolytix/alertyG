FROM golang:1.25-alpine AS builder

WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -trimpath -o alertyg ./cmd/app

FROM alpine:3.24.1

RUN apk add --no-cache tini ca-certificates tzdata && \
    adduser -D -H -s /sbin/nologin alertyg

COPY --from=builder /build/alertyg /usr/local/bin/alertyg

USER alertyg

ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/alertyg"]
CMD ["-config", "/etc/alertyg/config.toml"]
