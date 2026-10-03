# Stage 1: Build the Go binary
FROM golang:1.25.11-alpine AS builder

WORKDIR /src

# The monolith module replaces ../ofm-common, so build from the repository
# root and preserve that module layout inside the builder image.
COPY ofm-common /src/ofm-common
COPY ofm-monolith/go.mod ofm-monolith/go.sum ./ofm-monolith/
WORKDIR /src/ofm-monolith
RUN go mod download

COPY ofm-monolith /src/ofm-monolith

# Build the app
RUN go build -mod=mod -o /out/app ./cmd/ofm_backend

# Stage 2: Run the Go app in a minimal image
FROM alpine:latest

WORKDIR /app

# Install CA certificates (required for HTTPS)
RUN apk --no-cache add ca-certificates

# Copy binary from builder
COPY --from=builder /out/app .

# 🔑 Copy keys from builder stage
# The legacy repository contains the two PEM files under reversed filenames.
# Normalize the runtime names so startup loads the existing key instead of
# blocking on RSA key generation in a low-entropy container.
COPY --from=builder /src/ofm-monolith/keys/public.pem ./keys/private.pem
COPY --from=builder /src/ofm-monolith/keys/private.pem ./keys/public.pem
COPY --from=builder /src/ofm-monolith/internal ./internal
COPY --from=builder /src/ofm-monolith/cmd ./cmd
COPY --from=builder /src/ofm-monolith/migration ./migration

# Expose the port your Fiber app runs on (default is 3000 or 8000)
EXPOSE 8000

# Run the app
CMD ["./app"]
