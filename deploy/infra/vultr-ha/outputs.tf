# Shaped for wire.sh (deploy/infra/vultr/wire/servers.sh). load_balancers is not among them: the provider
# does not say which addresses a load balancer connects from. outputs.sh adds them from the API.

output "platform_domain" {
  value = var.platform_domain
}

output "layout" {
  value = "combined"
}

output "workload_cluster_ids" {
  value = []
}

output "servers" {
  value = [
    for n in sort(var.servers) : {
      name       = n
      ssh        = "ubuntu@${vultr_instance.node[n].main_ip}"
      public_ip  = vultr_instance.node[n].main_ip
      private_ip = vultr_instance.node[n].internal_ip
    }
  ]
}

output "nodes" {
  value = {
    platform = {
      role = "platform"
      arch = "amd64"
      ip   = vultr_instance.node[local.first].main_ip
    }
  }
}

output "load_balancer_ids" {
  value = {
    management = vultr_load_balancer.management.id
    tenant     = vultr_load_balancer.tenant.id
  }
}

output "management_names" {
  description = "What the management certificate must hold."
  value       = local.management_names
}

output "dns_records" {
  value = local.dns_records
}

output "outside" {
  description = "The server outside the cluster (outside/install.sh), or null."
  value = var.outside ? {
    host      = local.outside_name
    ssh       = "ubuntu@${vultr_instance.outside[0].main_ip}"
    public_ip = vultr_instance.outside[0].main_ip
  } : null
}
