output "nodes" {
  description = "Per node: role, addresses and SSH target. check.sh reads this."
  value = {
    for id, n in var.nodes : id => {
      role       = n.role
      ip         = local.instances[id].main_ip
      private_ip = local.instances[id].internal_ip
      ssh        = "ubuntu@${local.instances[id].main_ip}"
    }
  }
}

output "server" {
  description = "The node that runs the k3s server."
  value       = local.server_id
}
