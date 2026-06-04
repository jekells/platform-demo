# Development environment — commit this file, it has no secrets
project            = "platform-demo"
environment        = "dev"
location           = "eastus"
kubernetes_version = "1.29"
node_count         = 2
node_vm_size       = "Standard_D2s_v3"
vnet_address_space = "10.0.0.0/16"
aks_subnet_cidr    = "10.0.1.0/24"
