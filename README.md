# platform-demo

A production-grade cloud-native platform built to demonstrate end-to-end DevOps engineering practices: GitOps CI/CD, Infrastructure as Code, service mesh, and full-stack observability — all running on Azure Kubernetes Service.

---

## Architecture Overview

```
                        ┌─────────────────────────────────────────┐
                        │              Azure AKS Cluster           │
                        │                                          │
  Internet              │   ┌──────────┐     ┌──────────────────┐ │
──────────────►  Istio  │   │ gateway  │────►│  user-service    │ │
  :80          Ingress  │   │  :8080   │     │  :8081           │ │
               Gateway  │   │          │     └──────────────────┘ │
                        │   │          │     ┌──────────────────┐ │
                        │   │          │────►│  order-service   │ │
                        │   └──────────┘     │  :8082           │ │
                        │        │           └────────┬─────────┘ │
                        │        │                    │           │
                        │        ▼                    ▼           │
                        │   ┌─────────────────────────────────┐   │
                        │   │  Istio Service Mesh (mTLS)      │   │
                        │   │  Prometheus · Grafana · Loki    │   │
                        │   │  Tempo · OpenTelemetry          │   │
                        │   └─────────────────────────────────┘   │
                        └─────────────────────────────────────────┘
```

**order-service** calls **user-service** to validate a user exists before creating an order. This inter-service dependency drives the distributed tracing, service mesh traffic policy, and dependency alerting throughout the project.

---

## Tech Stack

| Category | Tools |
|---|---|
| Cloud | Azure (AKS, ACR, VNet) |
| IaC | Terraform |
| Containers | Docker (multi-stage, `FROM scratch`) |
| Orchestration | Kubernetes |
| CI | Argo Workflows + Kaniko |
| CD | Argo CD (GitOps) |
| Service Mesh | Istio (mTLS, traffic splitting, circuit breaking) |
| Metrics | Prometheus |
| Dashboards | Grafana |
| Logs | Grafana Loki + Promtail |
| Traces | OpenTelemetry → Grafana Tempo |
| Language | Go 1.22 |

---

## Repository Structure

```
platform-demo/
├── Makefile                        # All common operations as one-liners
├── go.work                         # Go workspace — ties all modules together
├── docker-compose.yml              # Local dev: runs all 3 services + OTel collector
│
├── gateway/                        # Public entry point — reverse proxies to services
│   ├── main.go
│   ├── go.mod
│   └── Dockerfile
│
├── user-service/                   # Manages users (GET /users/:id, POST /users)
│   ├── main.go
│   ├── go.mod
│   └── Dockerfile
│
├── order-service/                  # Manages orders, validates user via user-service
│   ├── main.go
│   ├── go.mod
│   └── Dockerfile
│
└── infra/
    ├── terraform/                  # Provisions AKS, ACR, VNet on Azure
    │   ├── main.tf
    │   ├── variables.tf
    │   ├── outputs.tf
    │   ├── terraform.tfvars
    │   └── modules/
    │       ├── aks/                # AKS cluster + node pools + RBAC
    │       ├── acr/                # Azure Container Registry
    │       └── networking/         # VNet + subnets
    │
    ├── k8s/                        # Kubernetes manifests (watched by Argo CD)
    │   ├── namespaces/
    │   ├── gateway/
    │   ├── user-service/
    │   └── order-service/
    │
    ├── argo/
    │   ├── workflows/              # CI pipeline + GitHub webhook trigger
    │   └── argocd/                 # Argo CD Application + RBAC
    │
    ├── istio/                      # mTLS, traffic splitting, AuthorizationPolicies
    │
    └── observability/              # Prometheus, Grafana, Loki, Tempo
        ├── prometheus/             # Scrape config + alert rules
        ├── grafana/                # Deployment + provisioned dashboards
        ├── loki/                   # Log aggregation + Promtail DaemonSet
        └── tempo/                  # Distributed trace backend
```

---

## CI/CD Pipeline

This project uses a **GitOps** model — git is the single source of truth for both application code and infrastructure state.

```
  git push
     │
     ▼
Argo Events (GitHub webhook)
     │
     ▼
Argo Workflows (CI)
  ├── git clone
  ├── golangci-lint
  ├── go test ./... -race
  ├── docker build (Kaniko — no Docker daemon needed)
  ├── push image to ACR
  └── commit updated image tag → infra/k8s/<service>/deployment.yaml
                                          │
                                          ▼
                                    Argo CD detects diff
                                          │
                                          ▼
                                    sync to AKS cluster
```

Argo CD runs with `selfHeal: true` and `prune: true` — any manual `kubectl` change is automatically reverted within minutes. The cluster state always matches what's in git.

---

## Getting Started

### Prerequisites

- [Azure CLI](https://docs.microsoft.com/en-us/cli/azure/install-azure-cli)
- [Terraform >= 1.7](https://developer.hashicorp.com/terraform/downloads)
- [kubectl](https://kubernetes.io/docs/tasks/tools/)
- [Helm](https://helm.sh/docs/intro/install/)
- [Go 1.22](https://go.dev/dl/)
- [Docker](https://docs.docker.com/get-docker/)

### 1. Run locally with Docker Compose

The fastest way to see everything working:

```bash
git clone https://github.com/jekells/platform-demo
cd platform-demo

docker compose up --build
```

Then test the API:

```bash
# Get a user
curl http://localhost:8080/users/u1

# Create an order (validates user exists first)
curl -X POST http://localhost:8080/orders \
  -H "Content-Type: application/json" \
  -d '{"id":"o1","user_id":"u1","item":"widget","amount":9.99}'

# Create a user
curl -X POST http://localhost:8080/users \
  -H "Content-Type: application/json" \
  -d '{"id":"u3","name":"Carol","email":"carol@example.com"}'

# Try an order for a non-existent user — returns 422
curl -X POST http://localhost:8080/orders \
  -H "Content-Type: application/json" \
  -d '{"id":"o2","user_id":"u99","item":"gadget","amount":4.99}'
```

### 2. Provision Azure infrastructure

```bash
# Login to Azure
az login

# Create remote state storage (one-time)
az group create --name tfstate-rg --location eastus
az storage account create --name platformdemotfstate \
  --resource-group tfstate-rg --sku Standard_LRS

# Provision AKS + ACR + VNet
make tf-init
make tf-plan
make tf-apply

# Configure kubectl
$(terraform -chdir=infra/terraform output -raw get_credentials_command)
```

### 3. Install Istio

```bash
chmod +x infra/istio/install-istio.sh
./infra/istio/install-istio.sh
```

### 4. Deploy Argo CD + Argo Workflows

```bash
# Argo CD
kubectl create namespace argocd
kubectl apply -n argocd \
  -f https://raw.githubusercontent.com/argoproj/argo-cd/stable/manifests/install.yaml
kubectl apply -f infra/argo/argocd/install.yaml
kubectl apply -f infra/argo/argocd/application.yaml

# Argo Workflows
kubectl create namespace argo
kubectl apply -n argo \
  -f https://github.com/argoproj/argo-workflows/releases/latest/download/install.yaml
kubectl apply -f infra/argo/workflows/ci-pipeline.yaml
kubectl apply -f infra/argo/workflows/github-trigger.yaml
```

### 5. Deploy the observability stack

```bash
chmod +x infra/observability/install-observability.sh
./infra/observability/install-observability.sh
```

### 6. Build and deploy the services

```bash
# Build + push images to ACR
make push

# Deploy k8s manifests (Argo CD will also do this automatically going forward)
make deploy
```

### 7. Access Grafana

```bash
kubectl get svc grafana -n monitoring   # get external IP

# Or port-forward locally
kubectl port-forward svc/grafana -n monitoring 3000:3000
# open http://localhost:3000  (admin / changeme)
```

---

## Observability

### Metrics (Prometheus + Grafana)

Each service exposes a `/metrics` endpoint with:

- `*_http_requests_total` — request count by method, path, status
- `*_http_request_duration_seconds` — latency histogram (used for P99)
- `order_service_user_lookup_total` — dependency health counter with `found/not_found/error` labels

The provisioned Grafana dashboard shows all four of Google's Golden Signals: request rate, error rate, P99 latency, and resource saturation.

### Logs (Loki + Promtail)

Promtail runs as a DaemonSet and ships all pod logs to Loki automatically. Logs are labelled by `namespace`, `app`, `version`, and `level`. The Grafana datasource is configured to extract `trace_id` from log lines and link directly to the corresponding Tempo trace.

### Traces (OpenTelemetry + Tempo)

All three services are instrumented with the OpenTelemetry Go SDK. The `otelhttp` transport in `order-service` and `gateway` propagates trace context in outgoing HTTP headers — a single request through the system produces one waterfall trace spanning all three services in Grafana Tempo.

### Alerts

| Alert | Condition | Severity |
|---|---|---|
| `ServiceDown` | No successful responses for 5m | Critical |
| `HighErrorRate` | >5% error rate for 2m | Warning |
| `HighLatency` | P99 > 1s for 5m | Warning |
| `UserServiceLookupErrors` | >10% of user lookups failing | Critical |
| `PodHighCPU` | >80% CPU limit for 10m | Warning |

---

## Istio Service Mesh

### mTLS

`PeerAuthentication` is set to `STRICT` in the `platform` namespace — all pod-to-pod communication is mutually authenticated and encrypted. No application code changes required; the Envoy sidecar handles it transparently.

### Traffic Splitting (Canary Releases)

`VirtualService` weights are set to `v1: 100 / v2: 0` by default. To perform a canary release:

```bash
# Shift 10% to v2
kubectl patch virtualservice user-service -n platform --type=merge -p '
{"spec":{"http":[{"route":[
  {"destination":{"host":"user-service","subset":"v1"},"weight":90},
  {"destination":{"host":"user-service","subset":"v2"},"weight":10}
]}]}}'

# Watch error rate in Grafana — if healthy, promote to 50/50, then 100
# To rollback instantly:
kubectl patch virtualservice user-service -n platform --type=merge -p '
{"spec":{"http":[{"route":[
  {"destination":{"host":"user-service","subset":"v1"},"weight":100},
  {"destination":{"host":"user-service","subset":"v2"},"weight":0}
]}]}}'
```

### Authorization Policy

Services can only be reached by authorized callers:

| Service | Allowed callers |
|---|---|
| `user-service` | `order-service`, `gateway` |
| `order-service` | `gateway` |
| `gateway` | Istio ingress gateway |

---

## Makefile Reference

```bash
make tf-init       # terraform init
make tf-plan       # terraform plan
make tf-apply      # provision Azure infrastructure
make tf-destroy    # tear down all Azure resources
make build         # docker build all 3 services
make push          # build + push images to ACR
make deploy        # kubectl apply all k8s manifests
make logs          # tail logs for all services
make local-up      # docker compose up --build
make local-down    # docker compose down
```

---

## Design Decisions

**`FROM scratch` Docker images** — no shell, no package manager, no unused binaries. Images are ~10MB vs ~200MB for a typical Alpine-based image. Reduces attack surface and speeds up pulls.

**Kaniko for image builds** — builds Docker images inside Kubernetes without a privileged Docker daemon. More secure than Docker-in-Docker for CI workloads.

**Two AKS node pools** — a `system` pool for kube-system workloads and an `app` pool (tainted `workload=app:NoSchedule`) for platform services. Prevents noisy-neighbour resource contention.

**`lifecycle { ignore_changes }` on node count** — prevents Terraform from reverting autoscaler-driven node count changes during `terraform apply`.

**`ignoreDifferences` on replica count in Argo CD** — same philosophy: the HPA owns replica count at runtime; Argo CD should not fight it.

**Remote Terraform state** — state stored in Azure Blob Storage with a backend lock, not locally. Safe for team use and CI pipelines.

---

## License

MIT
