output "resource_group_name" {
  description = "Name of the main resource group"
  value       = azurerm_resource_group.main.name
}

output "aks_cluster_name" {
  description = "Name of the AKS cluster"
  value       = module.aks.cluster_name
}

output "acr_login_server" {
  description = "ACR login server URL (use this in your docker push commands)"
  value       = module.acr.login_server
}

output "get_credentials_command" {
  description = "Run this to configure kubectl after apply"
  value       = "az aks get-credentials --resource-group ${azurerm_resource_group.main.name} --name ${module.aks.cluster_name}"
}

output "kubeconfig" {
  description = "Raw kubeconfig — store this in your CI secret manager"
  value       = module.aks.kubeconfig
  sensitive   = true
}
