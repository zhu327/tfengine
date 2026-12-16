# Build stage
FROM golang:1.24-alpine AS builder

WORKDIR /build

# Copy go mod files
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY . .

# Build worker and HTTP API binaries
RUN CGO_ENABLED=0 GOOS=linux go build -o tfengine ./cmd/worker && \
    CGO_ENABLED=0 GOOS=linux go build -o tfengine-http ./cmd/http

# Runtime stage
FROM hashicorp/terraform:1.9

# Install dependencies and normalize Terraform binary path expected by config.yaml
RUN apk add --no-cache ca-certificates && \
    if [ ! -e /usr/bin/terraform ] && [ -e /bin/terraform ]; then ln -s /bin/terraform /usr/bin/terraform; fi

WORKDIR /app

# Copy binaries from builder
COPY --from=builder /build/tfengine /app/tfengine
COPY --from=builder /build/tfengine-http /app/tfengine-http

# Copy config file (can be overridden by volume mount)
COPY config.yaml /app/config.yaml

# Copy templates
COPY templates /app/templates

# Create workspace directory
RUN mkdir -p /data/tasks

# Set environment variables for Terraform automation
ENV TF_IN_AUTOMATION=true
ENV TF_INPUT=0

# Run as non-root user
RUN addgroup -g 1000 tfengine && \
    adduser -D -u 1000 -G tfengine tfengine && \
    chown -R tfengine:tfengine /app /data

USER tfengine

# Default command
ENTRYPOINT ["/app/tfengine"]
CMD ["-config", "/app/config.yaml"]

