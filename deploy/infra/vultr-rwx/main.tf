# A throwaway multi-node k3s cluster to check a ReadWriteMany StorageClass (Longhorn) before it is
# enabled for minerva's Volumes (docs/todo/volume-rwx-implementation-todo.md, Phase 5). Not
# minerva itself: plain k3s with flannel, gVisor, metrics-server. No DNS, no Cloudflare, no TLS
# names: everything is reached by IP. `tofu destroy` removes it all.

locals {
  files_dir = "${path.module}/../../../pkg/k3snode/files"
  file = {
    sysctl       = trimsuffix(file("${local.files_dir}/sysctl.conf"), "\n")
    containerd   = trimsuffix(file("${local.files_dir}/containerd-config-v3.toml.tmpl"), "\n")
    runtimeclass = trimsuffix(file("${local.files_dir}/runtimeclass-gvisor.yaml"), "\n")
  }

  # The k3s server is the first storage node by name; the other nodes are agents.
  storage_ids = sort([for id, n in var.nodes : id if n.role == "storage"])
  server_id   = local.storage_ids[0]
  agent_ids   = [for id in sort(keys(var.nodes)) : id if id != local.server_id]

  vpc_cidr = "${vultr_vpc.this.v4_subnet}/${vultr_vpc.this.v4_subnet_mask}"
  # Longhorn puts replicas only on nodes carrying this label (setting createDefaultDiskLabeledNodes).
  node_labels = { for id, n in var.nodes : id => n.role == "storage" ? ["node.longhorn.io/create-default-disk=true", "rwx-check/role=storage"] : ["rwx-check/role=client"] }
}

data "vultr_os" "node" {
  filter {
    name   = "name"
    values = [var.os_name]
  }
}

# The agents and the server's clients reach each other on the VPC addresses; the join token is
# in user_data (the metadata service), acceptable only because the cluster is thrown away.
resource "random_password" "k3s_token" {
  length  = 40
  special = false
}

resource "vultr_vpc" "this" {
  region         = var.region
  description    = "minerva-rwx-check"
  v4_subnet      = "10.0.0.0"
  v4_subnet_mask = 24
}

resource "vultr_ssh_key" "admin" {
  name    = "minerva-rwx-check"
  ssh_key = var.ssh_public_key
}

resource "vultr_firewall_group" "node" {
  description = "minerva-rwx-check"
}

resource "vultr_firewall_rule" "admin" {
  for_each = { for pair in setproduct([22, 6443], var.admin_cidrs) : "${pair[0]}/${pair[1]}" => pair }

  firewall_group_id = vultr_firewall_group.node.id
  notes             = "admin ${each.key}"
  protocol          = "tcp"
  ip_type           = "v4"
  subnet            = split("/", each.value[1])[0]
  subnet_size       = tonumber(split("/", each.value[1])[1])
  port              = tostring(each.value[0])
}

# Phase 1c of the multi-cluster window found that a firewall group does not filter VPC traffic;
# these rules say what is intended anyway: every port between the nodes, nothing else.
resource "vultr_firewall_rule" "vpc" {
  for_each = toset(["tcp", "udp"])

  firewall_group_id = vultr_firewall_group.node.id
  notes             = "vpc ${each.key}"
  protocol          = each.key
  ip_type           = "v4"
  subnet            = vultr_vpc.this.v4_subnet
  subnet_size       = vultr_vpc.this.v4_subnet_mask
  port              = "1:65535"
}

# The k3s server gets a reserved IP so that its address is known before it exists (tls-san).
resource "vultr_reserved_ip" "server" {
  label   = "minerva-rwx-check"
  region  = var.region
  ip_type = "v4"
}

locals {
  common = {
    k3s_version    = var.k3s_version
    gvisor_release = var.gvisor_release
    ssh_key        = var.ssh_public_key
    token          = random_password.k3s_token.result
    sysctl         = indent(6, local.file.sysctl)
    containerd     = indent(6, local.file.containerd)
    runtimeclass   = indent(6, local.file.runtimeclass)
  }
}

resource "vultr_instance" "server" {
  label             = "rwx-check-${local.server_id}"
  hostname          = "rwx-check-${local.server_id}"
  region            = var.region
  plan              = var.nodes[local.server_id].plan
  os_id             = data.vultr_os.node.id
  tags              = ["minerva", "rwx-check"]
  reserved_ip_id    = vultr_reserved_ip.server.id
  vpc_ids           = [vultr_vpc.this.id]
  firewall_group_id = vultr_firewall_group.node.id
  ssh_key_ids       = [vultr_ssh_key.admin.id]
  enable_ipv6       = false
  backups           = "disabled"
  ddos_protection   = false
  activation_email  = false

  user_data = templatefile("${path.module}/cloud-init.yaml.tftpl", merge(local.common, {
    hostname   = "rwx-check-${local.server_id}"
    node_name  = local.server_id
    mode       = "server"
    server_url = ""
    tls_san    = vultr_reserved_ip.server.subnet
    labels     = join(",", local.node_labels[local.server_id])
  }))
}

resource "vultr_instance" "agent" {
  for_each = toset(local.agent_ids)

  label             = "rwx-check-${each.key}"
  hostname          = "rwx-check-${each.key}"
  region            = var.region
  plan              = var.nodes[each.key].plan
  os_id             = data.vultr_os.node.id
  tags              = ["minerva", "rwx-check"]
  vpc_ids           = [vultr_vpc.this.id]
  firewall_group_id = vultr_firewall_group.node.id
  ssh_key_ids       = [vultr_ssh_key.admin.id]
  enable_ipv6       = false
  backups           = "disabled"
  ddos_protection   = false
  activation_email  = false

  # The server's VPC address: an agent joins over the VPC, never over the public address.
  user_data = templatefile("${path.module}/cloud-init.yaml.tftpl", merge(local.common, {
    hostname   = "rwx-check-${each.key}"
    node_name  = each.key
    mode       = "agent"
    server_url = "https://${vultr_instance.server.internal_ip}:6443"
    tls_san    = ""
    labels     = join(",", local.node_labels[each.key])
  }))
}

locals {
  instances = merge({ (local.server_id) = vultr_instance.server }, vultr_instance.agent)
}
