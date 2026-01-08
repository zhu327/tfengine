# Build the Docker image
docker build -t tfengine:latest .

# Or with a specific tag
docker build -t tfengine:v1.0.0 .

# Run locally with docker-compose
docker-compose up -d

# Or push to registry
docker push tfengine:v1.0.0

