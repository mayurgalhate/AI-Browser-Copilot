# ---- Build Stage ----
FROM golang:alpine AS builder

WORKDIR /app

# Copy go mod files first (layer caching)
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY . .

# Build the binary
RUN CGO_ENABLED=0 GOOS=linux go build -o server main.go

# ---- Run Stage ----
FROM alpine:3.19

WORKDIR /app

# Install ca-certificates for HTTPS calls to LLM APIs and create non-root user
RUN apk --no-cache add ca-certificates \
    && addgroup -S appgroup \
    && adduser -S appuser -G appgroup

# Copy binary from builder
COPY --from=builder /app/server .
RUN chown appuser:appgroup /app/server

USER appuser

EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO- http://127.0.0.1:${PORT:-8080}/health >/dev/null || exit 1

CMD ["./server"]
