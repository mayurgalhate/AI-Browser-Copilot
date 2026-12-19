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

# Install ca-certificates for HTTPS calls to Groq API
RUN apk --no-cache add ca-certificates

# Copy binary from builder
COPY --from=builder /app/server .

EXPOSE 8080

CMD ["./server"]
