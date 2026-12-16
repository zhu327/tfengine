#!/bin/sh
set -eu

# Build local binaries
make build
make build-http

# Build the Docker image
docker build -t tfengine:latest .
