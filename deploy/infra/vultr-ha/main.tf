# The first release's production layout on Vultr (docs/guides/production-install.md): three nodes in one
# VPC, a load balancer for the management names and one for tenant traffic, and the DNS records. k3s and
# everything above it is installed by deploy/infra/vultr/wire/wire.sh, as in production.
# `tofu destroy` removes it all.

locals {
  first = sort(var.servers)[0]

  # Every name the management load balancer answers; its certificate must hold all of them.
  management_names = [for n in ["api", "console", "hydra", "mcp", "registry", "s3"] : "${n}.${var.platform_domain}"]

  outside_name = "backup.${var.platform_domain}"

  dns_records = merge(
    { for n in local.management_names : n => vultr_load_balancer.management.ipv4 },
    { "*.apps.${var.platform_domain}" = vultr_load_balancer.tenant.ipv4 },
    { "api-platform.${var.platform_domain}" = vultr_instance.node[local.first].main_ip },
    var.outside ? { (local.outside_name) = vultr_instance.outside[0].main_ip } : {},
  )

  # The leaf, then the chain, as the API takes them.
  certificates = [for c in split("-----END CERTIFICATE-----", file(pathexpand(var.management_cert_file))) : "${trimspace(c)}\n-----END CERTIFICATE-----\n" if trimspace(c) != ""]
}

data "vultr_os" "node" {
  filter {
    name   = "name"
    values = [var.os_name]
  }
}

resource "vultr_vpc" "this" {
  region         = var.region
  description    = "minerva-ha"
  v4_subnet      = "10.0.0.0"
  v4_subnet_mask = 24
}

resource "vultr_ssh_key" "admin" {
  name    = "minerva-ha"
  ssh_key = var.ssh_public_key
}

resource "vultr_firewall_group" "node" {
  description = "minerva-ha"
}

# The public side of a node admits its administrators and nobody else. The load balancers and the other
# nodes come over the VPC, which a firewall group does not filter (deploy/infra/vultr, Phase 1c).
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

resource "vultr_instance" "node" {
  for_each = var.servers

  label             = "minerva-ha-${each.key}"
  hostname          = each.key
  region            = var.region
  plan              = var.plan
  os_id             = data.vultr_os.node.id
  tags              = ["minerva", "minerva-ha"]
  vpc_ids           = [vultr_vpc.this.id]
  firewall_group_id = vultr_firewall_group.node.id
  ssh_key_ids       = [vultr_ssh_key.admin.id]
  enable_ipv6       = false # the firewall rules and egressDenyCIDRs are IPv4 only
  backups           = "disabled"
  ddos_protection   = false
  activation_email  = false

  # Readable from the node's metadata service, so it holds no secret.
  user_data = templatefile("${path.module}/cloud-init.yaml.tftpl", {
    hostname = each.key
    ssh_key  = var.ssh_public_key
    vpc_cidr = "${vultr_vpc.this.v4_subnet}/${vultr_vpc.this.v4_subnet_mask}"
  })

  lifecycle {
    # An edited cloud-init or a newer image must not recreate a node that holds data.
    ignore_changes = [user_data, os_id]
  }
}

# TLS ends here; the nodes' port 8000 (Traefik's web entryPoint) is plain HTTP inside the VPC.
resource "vultr_load_balancer" "management" {
  region             = var.region
  label              = "minerva-ha-management"
  vpc                = vultr_vpc.this.id
  attached_instances = sort([for n in var.servers : vultr_instance.node[n].id]) # the order the API answers in
  proxy_protocol     = false

  forwarding_rules {
    frontend_protocol = "https"
    frontend_port     = 443
    backend_protocol  = "http"
    backend_port      = 8000
  }

  # TCP: an HTTP check accepts only a 2xx, and Traefik answers 404 to a name it does not know.
  health_check {
    protocol            = "tcp"
    port                = 8000
    check_interval      = 5
    response_timeout    = 3
    unhealthy_threshold = 2
    healthy_threshold   = 2
  }

  # The provider wants "/", the API answers "" for a TCP check: without this every plan differs.
  lifecycle {
    ignore_changes = [health_check[0].path]
  }

  ssl {
    private_key = file(pathexpand(var.management_key_file))
    certificate = local.certificates[0]
    chain       = join("", slice(local.certificates, 1, length(local.certificates)))
  }
}

# TLS passes through to Traefik, so only the PROXY protocol can say who the client is.
resource "vultr_load_balancer" "tenant" {
  region             = var.region
  label              = "minerva-ha-tenant"
  vpc                = vultr_vpc.this.id
  attached_instances = sort([for n in var.servers : vultr_instance.node[n].id]) # the order the API answers in
  proxy_protocol     = true

  dynamic "forwarding_rules" {
    for_each = [443, 80]
    content {
      frontend_protocol = "tcp"
      frontend_port     = forwarding_rules.value
      backend_protocol  = "tcp"
      backend_port      = forwarding_rules.value
    }
  }

  health_check {
    protocol            = "tcp"
    port                = 443
    check_interval      = 5
    response_timeout    = 3
    unhealthy_threshold = 2
    healthy_threshold   = 2
  }

  # The provider wants "/", the API answers "" for a TCP check: without this every plan differs.
  lifecycle {
    ignore_changes = [health_check[0].path]
  }
}

resource "cloudflare_dns_record" "this" {
  # The names are known at plan time, the addresses are not.
  for_each = toset(concat(local.management_names, ["*.apps.${var.platform_domain}", "api-platform.${var.platform_domain}"], var.outside ? [local.outside_name] : []))

  zone_id = var.cloudflare_zone_id
  name    = each.key
  type    = "A"
  content = local.dns_records[each.key]
  ttl     = var.dns_ttl
  proxied = false
}
