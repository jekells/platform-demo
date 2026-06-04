variable "project"             { type = string }
variable "environment"         { type = string }
variable "location"            { type = string }
variable "resource_group_name" { type = string }
variable "subnet_id"           { type = string }
variable "acr_id"              { type = string }
variable "kubernetes_version"  { type = string }
variable "node_count"          { type = number }
variable "node_vm_size"        { type = string }
variable "tags"                { type = map(string) }

resource "azurerm_kubernetes_cluster" "main" {
  name                = "${var.project}-${var.environment}-aks"
  location            = var.location
  resource_group_name = var.resource_group_name
  dns_prefix          = "${var.project}-${var.environment}"
  kubernetes_version  = var.kubernetes_version
  tags                = var.tags

  # System node pool — runs kube-system workloads
  default_node_pool {
    name                 = "system"
    node_count           = var.node_count
    vm_size              = var.node_vm_size
    vnet_subnet_id       = var.subnet_id
    os_disk_size_gb      = 50
    type                 = "VirtualMachineScaleSets"

    # Autoscaler — min/max give you something to talk about in interviews
    enable_auto_scaling  = true
    min_count            = 2
    max_count            = 5

    upgrade_settings {
      max_surge = "33%"
    }
  }

  # Workload node pool — runs your microservices
  # Defined separately so system and app pods don't compete for resources
  # (comment out if Azure free credits are tight — uses node_count × vm_size)

  # Managed identity — no service principal secrets to rotate
  identity {
    type = "SystemAssigned"
  }

  network_profile {
    network_plugin    = "azure"   # Azure CNI — required for Istio
    network_policy    = "calico"
    load_balancer_sku = "standard"
  }

  # Enable the OIDC issuer so workloads can use Workload Identity
  oidc_issuer_enabled       = true
  workload_identity_enabled = true

  # Azure Monitor integration for container insights
  monitor_metrics {}

  lifecycle {
    ignore_changes = [
      # Prevent Terraform from reverting autoscaler-driven node count changes
      default_node_pool[0].node_count,
    ]
  }
}

# Separate app node pool — tainted so only your services land here
resource "azurerm_kubernetes_cluster_node_pool" "app" {
  name                  = "app"
  kubernetes_cluster_id = azurerm_kubernetes_cluster.main.id
  vm_size               = var.node_vm_size
  vnet_subnet_id        = var.subnet_id
  os_disk_size_gb       = 50
  enable_auto_scaling   = true
  min_count             = 1
  max_count             = 4

  node_taints = ["workload=app:NoSchedule"]
  node_labels = { "workload" = "app" }

  tags = var.tags
}

# Grant AKS pull access to ACR via managed identity
resource "azurerm_role_assignment" "aks_acr_pull" {
  scope                = var.acr_id
  role_definition_name = "AcrPull"
  principal_id         = azurerm_kubernetes_cluster.main.kubelet_identity[0].object_id
}

output "cluster_name" {
  value = azurerm_kubernetes_cluster.main.name
}

output "kubeconfig" {
  value     = azurerm_kubernetes_cluster.main.kube_config_raw
  sensitive = true
}

output "cluster_id" {
  value = azurerm_kubernetes_cluster.main.id
}

output "oidc_issuer_url" {
  value = azurerm_kubernetes_cluster.main.oidc_issuer_url
}
