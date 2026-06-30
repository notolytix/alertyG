FROM golang:1.25-alpine AS builder

WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -trimpath -o alertyG ./cmd/app

FROM alpine:3.24.1

RUN apk add --no-cache tini ca-certificates && \
    adduser -D -H -s /sbin/nologin alertyG

COPY --from=builder /build/alertyG /usr/local/bin/alertyG

RUN mkdir -p /var/lib/alertyG/data && \
    chown -R alertyG:alertyG /var/lib/alertyG

USER alertyG

ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/alertyG"]
CMD ["-config", "/etc/alertyG/config.toml"]
