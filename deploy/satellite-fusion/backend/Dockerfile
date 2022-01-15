# Stage 1: Build Container
FROM golang:1.22-alpine AS builder

WORKDIR /app

RUN apk add --no-cache git ca-certificates tzdata

COPY go.mod go.sum* ./
RUN go mod download || true

COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-w -s" \
    -o /app/command_server ./cmd/server/main.go

# Stage 2: Minimal Distroless / Alpine Runtime
FROM alpine:3.19

WORKDIR /app

RUN addgroup -S sentinel && adduser -S sentinel -G sentinel

COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /app/command_server /app/command_server

RUN mkdir -p /tmp/sentinel_ipc && chown -R sentinel:sentinel /tmp/sentinel_ipc /app

USER sentinel

EXPOSE 7070 8080

ENTRYPOINT ["/app/command_server"]
