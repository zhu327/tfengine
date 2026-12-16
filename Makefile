.PHONY: build build-http test clean run docker-build docker-push help

# Variables
BINARY_NAME=tfengine
DOCKER_IMAGE=zhu327/tfengine
VERSION?=latest

# Build the worker binary
build:
	@echo "Building $(BINARY_NAME)..."
	go build -o $(BINARY_NAME) ./cmd/worker
	@echo "Build complete: $(BINARY_NAME)"

# Build the HTTP API binary
build-http:
	@echo "Building $(BINARY_NAME)-http..."
	go build -o $(BINARY_NAME)-http ./cmd/http
	@echo "Build complete: $(BINARY_NAME)-http"

# Run tests
test:
	@echo "Running tests..."
	go test -v -race -coverprofile=coverage.out ./...
	@echo "Tests complete"

# Run tests with coverage report
coverage: test
	go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report generated: coverage.html"

# Clean build artifacts
clean:
	@echo "Cleaning..."
	rm -f $(BINARY_NAME) $(BINARY_NAME)-http
	rm -f coverage.out coverage.html
	@echo "Clean complete"

nilaway:
	nilaway ./...

# Run locally
run: build
	./$(BINARY_NAME) -config config.yaml

# Format code
fmt:
	@echo "Formatting code..."
	golines ./ -m 120 -w --base-formatter gofmt --no-reformat-tags
	gofumpt -l -w .
	@echo "Format complete"

# Lint code
lint:
	@echo "Linting code..."
	golangci-lint run
	@echo "Lint complete"

# Tidy dependencies
tidy:
	@echo "Tidying dependencies..."
	go mod tidy
	@echo "Tidy complete"

# Build Docker image
docker-build:
	@echo "Building Docker image: $(DOCKER_IMAGE):$(VERSION)"
	docker build -t $(DOCKER_IMAGE):$(VERSION) .
	@echo "Docker build complete"

# Push Docker image
docker-push: docker-build
	@echo "Pushing Docker image: $(DOCKER_IMAGE):$(VERSION)"
	docker push $(DOCKER_IMAGE):$(VERSION)
	@echo "Docker push complete"

# Initialize database (for development)
db-init:
	@echo "Database will be auto-initialized on first run"

# Help
help:
	@echo "TFEngine Makefile Commands:"
	@echo "  make build              - Build the worker binary"
	@echo "  make build-http         - Build the HTTP API binary"
	@echo "  make test               - Run tests"
	@echo "  make coverage           - Generate coverage report"
	@echo "  make clean              - Clean build artifacts"
	@echo "  make run                - Run locally"
	@echo "  make fmt                - Format code"
	@echo "  make lint               - Lint code"
	@echo "  make tidy               - Tidy dependencies"
	@echo "  make docker-build       - Build Docker image"
	@echo "  make docker-push        - Push Docker image"

