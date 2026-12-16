# TFEngine

[![Go Version](https://img.shields.io/badge/Go-1.24+-00ADD8?style=flat&logo=go)](https://go.dev/)
[![License](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

TFEngine is a Terraform automation service that executes infrastructure operations across multiple cloud providers through an asynchronous task queue system.

## Features

- **Multi-Cloud Credentials** - Environment mapping for Alibaba Cloud, AWS, Tencent Cloud, Huawei Cloud, Kingsoft Cloud, and Volcano Engine
- **Async Task Processing** - Powered by [Asynq](https://github.com/hibiken/asynq) for task distribution and retries
- **Plan/Apply Separation** - APPLY can be bound to a successful PLAN; direct apply is disabled by default
- **Artifact Persistence** - Saves plan, state, outputs, and logs to the database for recovery and inspection
- **Graceful Shutdown** - Waits for active workers during process shutdown (task cancellation is not currently exposed via API)
- **Resource Discovery** - Runs data-source-only templates and returns structured outputs

> Note: this project uses local Terraform state restored from task artifacts. It does not yet provide a remote state backend or cross-task state locking; avoid concurrent operations on the same infrastructure and prefer important-resource workflows after adding a shared state backend.

## Architecture

```
┌─────────────────────────────────────────────────────────────┐
│                      API / Business System                   │
└────────────────┬──────────────────────────┬─────────────────┘
                 │                          │
                 │ Enqueue Task             │ Poll Status
                 │                          │
                 ▼                          ▼
         ┌──────────────┐          ┌──────────────┐
         │ Asynq Queue  │          │   Database   │
         │   (Redis)    │          │   (MySQL)    │
         └──────┬───────┘          └──────▲───────┘
                │                         │
                │ Distribute              │ Update Status
                │                         │ Store Artifacts
                ▼                         │
         ┌──────────────────────────────┬─┘
         │    TFEngine Worker Pool      │
         │  ┌────────────────────────┐  │
         │  │  Task Handler          │  │
         │  │    ↓                   │  │
         │  │  Launcher              │  │
         │  │    ↓                   │  │
         │  │  Workspace Manager     │  │
         │  │    ↓                   │  │
         │  │  Credential Injector   │  │
         │  │    ↓                   │  │
         │  │  Terraform Executor    │  │
         │  │    ↓                   │  │
         │  │  Artifact Collector    │  │
         │  └────────────────────────┘  │
         └──────────────┬────────────────┘
                        │
                        ▼
         ┌─────────────────────────────┐
         │   Multi-Cloud Providers     │
         │  Aliyun | AWS | Tencent     │
         │  Huawei | Kingsoft | Volcano│
         └─────────────────────────────┘
```

## Task Types

| Type | Description |
|------|-------------|
| `PLAN` | Execute `terraform plan` and save plan file for review |
| `APPLY` | Apply an approved plan file (direct apply only when explicitly enabled) |
| `DESTROY` | Destroy resources with state restoration from parent task |
| `DISCOVERY` | Query cloud resource metadata using data sources only |

## Quick Start

### Prerequisites

- Go 1.24+
- Redis
- MySQL
- Terraform 1.9+ (the Docker image pins `hashicorp/terraform:1.9`)

### Installation

```bash
# Clone the repository
git clone https://github.com/zhu327/tfengine.git
cd tfengine

# Build the worker and HTTP API
make build
make build-http

# Run the worker
./tfengine -config config.yaml

# Run the HTTP API (in another terminal)
./tfengine-http -config config.yaml -port 8080
```

### Using Docker

```bash
# Build Docker image
make docker-build

# Or pull from registry
docker pull zhu327/tfengine:latest

# Run with Docker
docker run -d \
  -v /path/to/config.yaml:/app/config.yaml \
  -v /path/to/templates:/app/templates \
  zhu327/tfengine:latest
```

## Configuration

Create a `config.yaml` file:

```yaml
database:
  host: localhost
  port: 3306
  name: tfengine
  user: tfengine
  password: tfengine

asynq:
  redis_addr: localhost:6379
  concurrency: 5
  shutdown_timeout: 10m
  queues:
    critical: 6
    default: 3
    low: 1

terraform:
  binary_path: /usr/bin/terraform
  plugin_dir: ""  # leave empty for the public registry; set only for an offline plugin mirror
  workspace_root: /data/tasks
  allow_direct_apply: false

templates:
  storage_path: ./templates

logging:
  level: info
  add_source: true
  format: text  # json or text

server:
  api_token: ""  # set a strong token or provide TFENGINE_API_TOKEN; leave empty only in trusted local networks
```

## API Reference

TFEngine provides a RESTful API for task management. When `server.api_token` or `TFENGINE_API_TOKEN` is configured, every endpoint except `/health` requires `Authorization: Bearer <token>` or `X-API-Key: <token>`.

List tasks supports `status`, `parent_task_id`, `limit` (default 100, max 500) and `offset` query parameters; list items exclude the `logs` field (fetch a single task for its logs). `GET /health` is a liveness probe (always 200 while running), while `GET /ready` is a readiness probe that returns 503 when MySQL or Redis is unreachable. Re-executing a task that is already freshly `queued` returns `409` (a `queued` task becomes re-executable after 1 minute, to recover from an API crash between marking and enqueueing).

### Create Task

```bash
curl -X POST http://localhost:8080/api/v1/tasks \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer $TFENGINE_API_TOKEN" \
  -d '{
    "task_type": "PLAN",
    "template_dir": "execution/aws/ec2",
    "cloud_account_id": "account-123",
    "variables": {
      "instance_type": "t3.micro",
      "aws_region": "us-east-1"
    }
  }'
```

### Execute Task

```bash
curl -X POST http://localhost:8080/api/v1/tasks/{task_id}/execute \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer $TFENGINE_API_TOKEN" \
  -d '{
    "queue": "default"
  }'
```

### Get Task Status

```bash
curl http://localhost:8080/api/v1/tasks/{task_id} \
  -H "Authorization: Bearer $TFENGINE_API_TOKEN"
```

### List Task Files

```bash
curl http://localhost:8080/api/v1/tasks/{task_id}/files \
  -H "Authorization: Bearer $TFENGINE_API_TOKEN"
```

### Download Artifact

```bash
curl -OJ http://localhost:8080/api/v1/tasks/{task_id}/files/{file_name}/download \
  -H "Authorization: Bearer $TFENGINE_API_TOKEN"
```

## Development

```bash
# Run tests
make test

# Run tests with coverage
make coverage

# Format code
make fmt

# Lint code
make lint

```

## Roadmap

- [ ] Web UI for task management
- [ ] Terraform module registry integration
- [ ] Cost estimation before apply
- [ ] Drift detection
- [ ] Policy as Code (OPA/Sentinel)

## Contributing

Contributions are welcome! Please feel free to submit a Pull Request.

1. Fork the repository
2. Create your feature branch (`git checkout -b feature/amazing-feature`)
3. Commit your changes (`git commit -m 'Add some amazing feature'`)
4. Push to the branch (`git push origin feature/amazing-feature`)
5. Open a Pull Request

## License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.
