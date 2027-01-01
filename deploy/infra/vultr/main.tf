# Single-node k3s clusters on Vultr: the Platform (control plane), the dedicated Storage and Tenant
# NATS clusters, and the workload clusters. One VM per cluster in one VPC, no load balancer (Traefik
# or NATS takes the node's ports; Caddy on the Platform terminates TLS for the web entryPoint), no
# managed Kubernetes, no block storage, no backups. Everything here is destroyable with `tofu destroy`.

locals {
  # pkg/k3snode/files is shared with `minerva-operator clusters create`. Without the final newline,
  # so that indent() leaves no line of spaces.
  k3s_files_dir = "${path.module}/../../../pkg/k3snode/files"
  k3s_file = {
    sysctl          = trimsuffix(file("${local.k3s_files_dir}/sysctl.conf"), "\n")
    config          = trimsuffix(file("${local.k3s_files_dir}/k3s-config.yaml"), "\n")
    workload_issuer = trimsuffix(file("${local.k3s_files_dir}/k3s-config-workload-issuer.yaml"), "\n")
    containerd      = trimsuffix(file("${local.k3s_files_dir}/containerd-config-v3.toml.tmpl"), "\n")
    runtimeclass    = trimsuffix(file("${local.k3s_files_dir}/runtimeclass-gvisor.yaml"), "\n")
    cilium          = trimsuffix(file("${local.k3s_files_dir}/cilium.yaml"), "\n")
    oidc_discovery  = trimsuffix(file("${local.k3s_files_dir}/oidc-discovery-anonymous.yaml"), "\n")
    install         = trimsuffix(file("${local.k3s_files_dir}/install.sh"), "\n")
  }

  platform_id  = "platform"
  roles        = { for id, c in var.clusters : id => c.role }
  has_platform = contains(keys(var.clusters), local.platform_id)
  # Everything below is derived from role, never from "every key but platform": the Storage and NATS
  # clusters must not get the workload rules, the tenant wildcard or a place in the wiring's list.
  workload_ids = [for id, r in local.roles : id if r == "workload"]
  storage_id   = one([for id, r in local.roles : id if r == "storage"])
  nats_id      = one([for id, r in local.roles : id if r == "nats"])
  has_storage  = local.storage_id != null
  has_nats     = local.nats_id != null
  # Bare nodes (var.clusters[*].bare) get no k3s, so the wiring must not configure them.
  bare_ids     = [for id, c in var.clusters : id if c.bare]
  wireable_ids = [for id in local.workload_ids : id if !contains(local.bare_ids, id)]

  # kube-apiserver name of each cluster; it is a tls-san, so kubeconfigs and the Platform's
  # AuthenticationConfiguration discoveryURL use names, never IPs.
  api_host = { for id in keys(var.clusters) : id => "api-${id}.${var.platform_domain}" }

  # Only the Platform has a reserved IP: it is known before the instance, and the Platform's names
  # survive recreating it. The other nodes are named by their main IP, which a recreated node changes
  # (the records follow on the same apply). The firewall rules are their own resources, created after
  # the instances, so naming a peer by its main IP makes no cycle.
  public_ip  = { for id in keys(var.clusters) : id => id == local.platform_id ? vultr_reserved_ip.platform[0].subnet : vultr_instance.node[id].main_ip }
  private_ip = { for id in keys(var.clusters) : id => vultr_instance.node[id].internal_ip }
  # The API fills internal_ip for a node attached with vpc_ids (Phase 1c). The field is older than
  # VPC 2.0, so should it ever be empty, a peer's VPC side is admitted as the whole VPC,
  # which holds only this installation's nodes, instead of a rule with no address failing the apply.
  vpc_cidr       = "${vultr_vpc.this.v4_subnet}/${vultr_vpc.this.v4_subnet_mask}"
  private_source = { for id, ip in local.private_ip : id => ip != "" ? "${ip}/32" : local.vpc_cidr }
  world          = "0.0.0.0/0"

  # The clients of the dedicated clusters: the Platform's services and every workload cluster's Pods
  # (a bare node too: `clusters verify` checks the entrances from a cluster it joins).
  data_client_ids = concat(local.has_platform ? [local.platform_id] : [], local.workload_ids)

  # Ingress rules, keyed "<role>/<port>/<source>" so each is its own resource and the tests can
  # name them. Peers are admitted by both addresses (the receiving node sees the public one for
  # traffic to its public IP, the VPC one for traffic to its VPC IP; Phase 1c).
  #   Platform: 6443 (workload apiservers read the Platform's OIDC discovery and JWKS),
  #   8002 Traefik workload entryPoint (Hydra, iam-authz, otlp, Platform RPC; s3 while there is no
  #   Storage cluster), 4222 Traefik tenantnats entryPoint while there is no NATS cluster.
  #   Workload: 6443 from the Platform (kubeClusters, iam-admin's JWKS fetch).
  #   Storage: 443 (S3 through Traefik) and NATS: nats_client_port, from the Platform and the
  #   workload clusters; both: 443 from the Platform, whose Prometheus pulls /federate through
  #   their Traefik (federate-<id>.<domain>).
  admin_rules = merge([
    for role in toset(values(local.roles)) : {
      for pair in setproduct([22, 6443], var.admin_cidrs) :
      "${role}/${pair[0]}/admin-${pair[1]}" => { role = role, port = pair[0], source = pair[1] }
    }
  ]...)

  public_rules = merge([
    for role in setintersection(toset(values(local.roles)), toset(["platform", "workload"])) : {
      for port in [80, 443] : "${role}/${port}/world" => { role = role, port = port, source = local.world }
    }
  ]...)

  to_platform_ports = concat([6443, 8002], local.has_nats ? [] : [4222])
  to_platform_rules = local.has_platform ? merge([
    for pair in setproduct(local.to_platform_ports, local.workload_ids) : {
      "platform/${pair[0]}/${pair[1]}-public"  = { role = "platform", port = pair[0], source = "${local.public_ip[pair[1]]}/32" }
      "platform/${pair[0]}/${pair[1]}-private" = { role = "platform", port = pair[0], source = local.private_source[pair[1]] }
    }
  ]...) : {}

  from_platform_rules = local.has_platform && length(local.workload_ids) > 0 ? {
    "workload/6443/platform-public"  = { role = "workload", port = 6443, source = "${local.public_ip[local.platform_id]}/32" }
    "workload/6443/platform-private" = { role = "workload", port = 6443, source = local.private_source[local.platform_id] }
  } : {}

  # The data clusters' entrance port, by role; the admin reaches it too (e2e/devcluster from the
  # workstation, and checking the certificate).
  entrance_port = { storage = 443, nats = var.nats_client_port }
  data_roles    = [for r in ["storage", "nats"] : r if contains(values(local.roles), r)]

  entrance_rules = merge(flatten([
    for role in local.data_roles : [
      [for pair in setproduct([local.entrance_port[role]], local.data_client_ids) : {
        "${role}/${pair[0]}/${pair[1]}-public"  = { role = role, port = pair[0], source = "${local.public_ip[pair[1]]}/32" }
        "${role}/${pair[0]}/${pair[1]}-private" = { role = role, port = pair[0], source = local.private_source[pair[1]] }
      }],
      [for cidr in var.admin_cidrs : {
        "${role}/${local.entrance_port[role]}/admin-${cidr}" = { role = role, port = local.entrance_port[role], source = cidr }
      }],
    ]
  ])...)

  # /federate goes through each data cluster's Traefik on 443. The Storage node admits the Platform
  # to 443 already (S3); the NATS node admits it to 443 for this alone.
  federation_rules = local.has_platform && local.has_nats ? {
    "nats/443/platform-public"  = { role = "nats", port = 443, source = "${local.public_ip[local.platform_id]}/32" }
    "nats/443/platform-private" = { role = "nats", port = 443, source = local.private_source[local.platform_id] }
  } : {}

  # var.isolate_platform (TST-03) takes away every other way into the Platform. 80 and 443 are
  # otherwise open to the world, and the workload clusters use them too (registry, api), so
  # removing the peers' rules alone would not cut them off. The admin keeps the Console and CLI. The
  # node keeps its own addresses, so that the Platform itself is not cut off from its public names.
  isolation = var.isolate_platform && local.has_platform

  isolated_admin_rules = local.isolation ? merge([
    for pair in setproduct([80, 443], var.admin_cidrs) :
    { "platform/${pair[0]}/admin-${pair[1]}" = { role = "platform", port = pair[0], source = pair[1] } }
  ]...) : {}

  isolated_self_rules = local.isolation ? merge([
    for port in [80, 443] : {
      "platform/${port}/self-public"  = { role = "platform", port = port, source = "${local.public_ip[local.platform_id]}/32" }
      "platform/${port}/self-private" = { role = "platform", port = port, source = local.private_source[local.platform_id] }
    }
  ]...) : {}

  reachable_rules = {
    for key, rule in merge(local.public_rules, local.to_platform_rules) :
    key => rule if !(local.isolation && rule.role == "platform")
  }

  ingress_rules = merge(local.admin_rules, local.reachable_rules, local.from_platform_rules, local.entrance_rules, local.federation_rules, local.isolated_admin_rules, local.isolated_self_rules)

  # s3 and nats keep their public names when they move to their own clusters (the callers' endpoints
  # do not change); only the address does.
  s3_ip   = local.has_storage ? local.public_ip[local.storage_id] : try(local.public_ip[local.platform_id], null)
  nats_ip = local.has_nats ? local.public_ip[local.nats_id] : try(local.public_ip[local.platform_id], null)

  # Caddy on the Platform terminates s3 only while the Platform serves it.
  caddy_names = concat(var.platform_tls_names, local.has_storage ? [] : ["s3"])

  # name => address: the Platform names, s3 and nats, one apiserver name per cluster, the /federate
  # name of each data cluster, and the tenant
  # wildcard of each workload cluster (ADR-0080: <slug>-<hash>.<cluster>.apps.<domain>).
  # Record names must be known at plan time (for_each), so no condition here may look at an address.
  dns_records = merge(
    local.has_platform ? { for n in var.platform_public_names : "${n}.${var.platform_domain}" => local.public_ip[local.platform_id] } : {},
    local.has_platform || local.has_storage ? { "s3.${var.platform_domain}" = local.s3_ip } : {},
    local.has_platform || local.has_nats ? { "nats.${var.platform_domain}" = local.nats_ip } : {},
    { for id in keys(var.clusters) : local.api_host[id] => local.public_ip[id] },
    { for id in [for i in [local.storage_id, local.nats_id] : i if i != null] : "federate-${id}.${var.platform_domain}" => local.public_ip[id] },
    { for id in local.workload_ids : "*.${id}.apps.${var.platform_domain}" => local.public_ip[id] },
  )

  tags = concat(var.tags, ["minerva", "multicluster-test"])
}

data "vultr_os" "node" {
  filter {
    name   = "name"
    values = [var.os_name]
  }
}

# Every node in one VPC. A firewall group does not filter traffic between them on the VPC
# addresses (Phase 1c); the rules admit the peers' VPC addresses explicitly anyway.
resource "vultr_vpc" "this" {
  region         = var.region
  description    = "minerva-test"
  v4_subnet      = "10.0.0.0"
  v4_subnet_mask = 24
}

resource "vultr_ssh_key" "admin" {
  name    = "minerva-test"
  ssh_key = var.ssh_public_key
}

resource "vultr_firewall_group" "node" {
  for_each = toset(values(local.roles))

  description = "minerva-${each.key}"
}

# A firewall group drops what no rule admits. IPv4 only: the nodes have no IPv6 (enable_ipv6).
resource "vultr_firewall_rule" "ingress" {
  for_each = local.ingress_rules

  firewall_group_id = vultr_firewall_group.node[each.value.role].id
  notes             = each.key
  protocol          = "tcp"
  ip_type           = "v4"
  subnet            = split("/", each.value.source)[0]
  subnet_size       = tonumber(split("/", each.value.source)[1])
  port              = tostring(each.value.port)
}

resource "vultr_reserved_ip" "platform" {
  count = local.has_platform ? 1 : 0

  label   = "minerva-platform"
  region  = var.region
  ip_type = "v4"
}

resource "vultr_instance" "node" {
  for_each = var.clusters

  label    = "minerva-${each.key}"
  hostname = "minerva-${each.key}"
  region   = var.region
  plan     = each.value.plan
  os_id    = data.vultr_os.node.id
  tags     = concat(local.tags, ["cluster-${each.key}", "role-${each.value.role}"])

  # The Platform boots with its reserved IP as its main IP; the others with a fresh one.
  reserved_ip_id    = each.key == local.platform_id ? vultr_reserved_ip.platform[0].id : null
  vpc_ids           = [vultr_vpc.this.id]
  firewall_group_id = vultr_firewall_group.node[each.value.role].id
  ssh_key_ids       = [vultr_ssh_key.admin.id]

  # No IPv6: the firewall rules, admin_cidrs and the Environments' egressDenyCIDRs are IPv4 only
  # (Phase 0 decision). Nothing billed beyond the VM.
  enable_ipv6      = false
  backups          = "disabled"
  ddos_protection  = false
  activation_email = false

  # The metadata service (169.254.169.254) serves user_data to anything on the node that reaches
  # it, so it holds no secret: k3s tokens, keys and credentials are handed over by wire/wire.sh.
  user_data = each.value.bare ? templatefile("${path.module}/bare-cloud-init.yaml.tftpl", {
    hostname = "minerva-${each.key}"
    ssh_key  = var.ssh_public_key
    }) : templatefile("${path.module}/cloud-init.yaml.tftpl", {
    role        = each.value.role
    cluster_id  = each.key
    hostname    = "minerva-${each.key}"
    ssh_key     = var.ssh_public_key
    api_host    = local.api_host[each.key]
    k3s_version = var.k3s_version
    # What a k3s server is made of is shared with `minerva-operator clusters create`
    # (pkg/k3snode). Each is indented as a block scalar of write_files.
    k3s_sysctl = indent(6, local.k3s_file.sysctl)
    k3s_config = indent(6, join("\n", compact([
      replace(replace(local.k3s_file.config, "@@NODE_NAME@@", "minerva-${each.key}"), "@@API_HOST@@", local.api_host[each.key]),
      each.value.role == "workload" ? replace(local.k3s_file.workload_issuer, "@@CLUSTER_ID@@", each.key) : "",
    ])))
    k3s_containerd     = indent(6, local.k3s_file.containerd)
    k3s_runtimeclass   = indent(6, local.k3s_file.runtimeclass)
    k3s_cilium         = indent(6, replace(local.k3s_file.cilium, "@@CILIUM_VERSION@@", var.cilium_version))
    k3s_oidc_discovery = indent(6, local.k3s_file.oidc_discovery)
    k3s_install        = indent(6, local.k3s_file.install)
    cilium_version     = var.cilium_version
    gvisor_release     = var.gvisor_release
    caddy_version      = var.caddy_version
    caddy_hosts        = join(", ", [for n in local.caddy_names : "${n}.${var.platform_domain}"])
    caddy_acme_ca      = var.caddy_acme_ca
    acme_email         = var.acme_email
  })

  lifecycle {
    # Cloud-init runs once: editing it, or a newer image, must not silently recreate a node that
    # holds state. To apply a cloud-init change, replace the instance explicitly
    # (tofu apply -replace='vultr_instance.node["w1"]').
    ignore_changes = [user_data, os_id]
  }
}

resource "cloudflare_dns_record" "this" {
  for_each = local.dns_records

  zone_id = var.cloudflare_zone_id
  name    = each.key
  type    = "A"
  content = each.value
  ttl     = var.dns_ttl
  proxied = false # mTLS and TLS passthrough cannot go through Cloudflare's proxy
}

# routing-admin accepts a custom domain whose addresses are all among those of this name
# (ADR-0104). It takes one apps domain for the whole installation, while the tenant names are per
# cluster, so the one name has an A record per workload node. A subdomain pointing at either
# cluster passes, also the one its target is not on. For an apex routing-admin tells the owner to
# publish all of these addresses, which does not work with more than one cluster.
resource "cloudflare_dns_record" "routing_probe" {
  for_each = toset(local.workload_ids)

  zone_id = var.cloudflare_zone_id
  name    = "routing-probe.apps.${var.platform_domain}"
  type    = "A"
  content = local.public_ip[each.key]
  ttl     = var.dns_ttl
  proxied = false
}
