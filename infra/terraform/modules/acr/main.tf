variable "project"             { type = string }
variable "environment"         { type = string }
variable "location"            { type = string }
variable "resource_group_name" { type = string }
variable "tags"                { type = map(string) }

resource "azurerm_container_registry" "main" {
  # ACR names must be alphanumeric only, globally unique, 5-50 chars
  name                = replace("${var.project}${var.environment}acr", "-", "")
  resource_group_name = var.resource_group_name
  location            = var.location
  sku                 = "Basic"
  admin_enabled       = false   # AKS uses managed identity — no admin creds needed
  tags                = var.tags
}

output "acr_id" {
  value = azurerm_container_registry.main.id
}

output "login_server" {
  value = azurerm_container_registry.main.login_server
}
