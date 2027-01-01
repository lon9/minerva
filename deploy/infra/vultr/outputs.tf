output "nodes" {
  description = "Per cluster: role (platform, storage, nats or workload), architecture, addresses, kube-apiserver name and SSH target."
  value = {
    for id, c in var.clusters : id => {
      role       = c.role
      arch       = c.arch
      bare       = c.bare
      ip         = local.public_ip[id]
      private_ip = local.private_ip[id]
      api_host   = local.api_host[id]
      ssh        = "ubuntu@${local.public_ip[id]}"
    }
  }
}

output "platform_domain" {
  value = var.platform_domain
}

output "workload_cluster_ids" {
  description = "Workload clusters the wiring configures (bare nodes, and the Storage and NATS clusters, are left out)."
  value       = local.wireable_ids
}

output "dns_records" {
  description = "The records with one address each (the custom domain probe, with one per workload node, is not among them). s3 and nats point at the Storage and NATS clusters when they exist."
  value       = local.dns_records
}
