# platform-demo Makefile
# Usage: make <target>

ACR         ?= platformdemodevacr.azurecr.io
SERVICES    := user-service order-service gateway
TF_DIR      := infra/terraform
K8S_DIR     := infra/k8s

.PHONY: help tf-init tf-plan tf-apply tf-destroy build push deploy logs

help:
	@echo "Available targets:"
	@echo "  tf-init     — terraform init"
	@echo "  tf-plan     — terraform plan"
	@echo "  tf-apply    — terraform apply"
	@echo "  tf-destroy  — terraform destroy"
	@echo "  build       — docker build all services"
	@echo "  push        — push all images to ACR"
	@echo "  deploy      — apply all k8s manifests"
	@echo "  logs        — tail logs for all services"
	@echo "  local-up    — start everything with docker compose"

# ── Terraform ─────────────────────────────────────────────────────────────────

tf-init:
	cd $(TF_DIR) && terraform init

tf-plan:
	cd $(TF_DIR) && terraform plan -var-file=terraform.tfvars

tf-apply:
	cd $(TF_DIR) && terraform apply -var-file=terraform.tfvars -auto-approve

tf-destroy:
	cd $(TF_DIR) && terraform destroy -var-file=terraform.tfvars -auto-approve

tf-output:
	cd $(TF_DIR) && terraform output -json

# ── Docker ────────────────────────────────────────────────────────────────────

build:
	@for svc in $(SERVICES); do \
		echo "→ building $$svc"; \
		docker build -t $(ACR)/$$svc:latest ./$$svc; \
	done

push: build
	az acr login --name $(ACR)
	@for svc in $(SERVICES); do \
		echo "→ pushing $$svc"; \
		docker push $(ACR)/$$svc:latest; \
	done

# ── Kubernetes ────────────────────────────────────────────────────────────────

deploy:
	kubectl apply -f $(K8S_DIR)/namespaces/
	kubectl apply -f $(K8S_DIR)/user-service/
	kubectl apply -f $(K8S_DIR)/order-service/
	kubectl apply -f $(K8S_DIR)/gateway/

logs:
	@for svc in $(SERVICES); do \
		echo "=== $$svc ==="; \
		kubectl logs -n platform -l app=$$svc --tail=20 & \
	done; wait

# ── Local dev ─────────────────────────────────────────────────────────────────

local-up:
	docker compose up --build

local-down:
	docker compose down
