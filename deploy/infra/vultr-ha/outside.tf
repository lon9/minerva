# One small server that stands in for what a real installation keeps with other providers: the S3 storage
# of the off-cluster backups and the monitor that notices when the Platform is silent (outside/install.sh).
# Only for a rehearsal: it shares the nodes' provider, account and region, so it survives the loss of the
# nodes and not that of the account.

resource "vultr_firewall_group" "outside" {
  count = var.outside ? 1 : 0

  description = "minerva-ha-outside"
}

# Nodes come over the Internet, as they would to another provider. A node whose address changes is locked
# out of its own backups until the next apply (README, "A replaced node").
resource "vultr_firewall_rule" "outside" {
  for_each = var.outside ? merge(
    { for pair in setproduct([22, 443], var.admin_cidrs) : "${pair[0]}/${pair[1]}" => { port = pair[0], cidr = pair[1] } },
    { for n in var.servers : "443/${n}" => { port = 443, cidr = "${vultr_instance.node[n].main_ip}/32" } },
  ) : {}

  firewall_group_id = vultr_firewall_group.outside[0].id
  notes             = each.key
  protocol          = "tcp"
  ip_type           = "v4"
  subnet            = split("/", each.value.cidr)[0]
  subnet_size       = tonumber(split("/", each.value.cidr)[1])
  port              = tostring(each.value.port)
}

resource "vultr_instance" "outside" {
  count = var.outside ? 1 : 0

  label             = "minerva-ha-outside"
  hostname          = "outside"
  region            = var.region
  plan              = var.outside_plan
  os_id             = data.vultr_os.node.id
  tags              = ["minerva", "minerva-ha"]
  vpc_ids           = []
  firewall_group_id = vultr_firewall_group.outside[0].id
  ssh_key_ids       = [vultr_ssh_key.admin.id]
  enable_ipv6       = false # the firewall rules are IPv4 only
  backups           = "disabled"
  ddos_protection   = false
  activation_email  = false

  # Readable from the server's metadata service: the keys go over SSH afterwards.
  user_data = templatefile("${path.module}/outside-cloud-init.yaml.tftpl", { ssh_key = var.ssh_public_key })

  lifecycle {
    ignore_changes = [user_data, os_id]
  }
}
