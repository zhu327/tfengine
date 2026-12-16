.PHONY: build build-http test clean run docker-build docker-push deploy local-up local-down local-logs help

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

# Deploy to Kubernetes
deploy:
	@echo "Deploying to Kubernetes..."
	kubectl apply -f k8s/deployment.yaml
	@echo "Deployment complete"

# Update Kubernetes deployment with new image
update-deployment:
	@echo "Updating deployment with image: $(DOCKER_IMAGE):$(VERSION)"
	kubectl set image deployment/tfengine-worker -n tfengine worker=$(DOCKER_IMAGE):$(VERSION)
	kubectl rollout status deployment/tfengine-worker -n tfengine
	@echo "Deployment update complete"

# Start local environment with docker-compose
local-up:
	@echo "Starting local environment..."
	docker-compose up -d
	@echo "Local environment started"

# Stop local environment
local-down:
	@echo "Stopping local environment..."
	docker-compose down
	@echo "Local environment stopped"

# View logs from local environment
local-logs:
	docker-compose logs -f worker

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
	@echo "  make deploy             - Deploy to Kubernetes"
	@echo "  make update-deployment  - Update K8s deployment"
	@echo "  make local-up           - Start local environment"
	@echo "  make local-down         - Stop local environment"
	@echo "  make local-logs         - View local logs"

