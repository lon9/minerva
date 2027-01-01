# Offline behavioural checks (no credentials): `tofu test`. Providers are mocked.

mock_provider "vultr" {
  mock_data "vultr_os" {
    defaults = {
      id   = "2284"
      name = "Ubuntu 24.04 LTS x64"
    }
  }
  mock_resource "vultr_instance" {
    defaults = {
      id          = "instance-test"
      main_ip     = "198.51.100.20"
      internal_ip = "10.0.0.20"
    }
  }
  mock_resource "vultr_reserved_ip" {
    defaults = {
      id     = "reserved-ip-test"
      subnet = "198.51.100.10"
    }
  }
  mock_resource "vultr_vpc" {
    defaults = {
      id = "vpc-test"
    }
  }
  mock_resource "vultr_firewall_group" {
    defaults = {
      id = "firewall-group-test"
    }
  }
  mock_resource "vultr_ssh_key" {
    defaults = {
      id = "ssh-key-test"
    }
  }
}

mock_provider "cloudflare" {}

variables {
  domain_zone        = "example.com"
  cloudflare_zone_id = "zone"
  platform_domain    = "mc.example.com"
  admin_cidrs        = ["203.0.113.7/32"]
  ssh_public_key     = "ssh-ed25519 AAAA test"
  acme_email         = "ops@example.com"

  # The full layout of the window's step 4: the four nodes of the default plus w2.
  clusters = {
    platform = { role = "platform", plan = "vc2-6c-16gb" }
    storage  = { role = "storage", plan = "vc2-2c-4gb" }
    nats     = { role = "nats", plan = "vc2-2c-4gb" }
    w1       = { plan = "vc2-4c-8gb" }
    w2       = { plan = "vc2-4c-8gb" }
  }
}

run "five_clusters_get_their_own_address_and_names" {
  assert {
    condition     = sort(keys(output.nodes)) == tolist(["nats", "platform", "storage", "w1", "w2"])
    error_message = "want the Platform, the Storage and NATS clusters and two workload clusters"
  }

  assert {
    condition     = output.nodes["platform"].role == "platform" && output.nodes["storage"].role == "storage" && output.nodes["nats"].role == "nats" && output.nodes["w1"].role == "workload"
    error_message = "wire.sh tells the clusters apart by nodes[*].role"
  }

  assert {
    condition     = alltrue([for n in output.nodes : n.arch == "amd64"])
    error_message = "Vultr has no arm64"
  }

  assert {
    condition     = contains(keys(output.dns_records), "*.w1.apps.mc.example.com") && contains(keys(output.dns_records), "*.w2.apps.mc.example.com")
    error_message = "each workload cluster needs a tenant wildcard record (ADR-0080)"
  }

  assert {
    condition     = !contains(keys(output.dns_records), "*.storage.apps.mc.example.com") && !contains(keys(output.dns_records), "*.nats.apps.mc.example.com")
    error_message = "the Storage and NATS clusters run no tenant apps"
  }

  assert {
    condition     = alltrue([for n in ["console", "api", "hydra", "registry", "mcp", "iam-authz", "otlp", "s3", "nats", "workload", "api-platform", "api-storage", "api-nats", "api-w1", "api-w2"] : contains(keys(output.dns_records), "${n}.mc.example.com")])
    error_message = "the Platform needs its public names and every cluster an apiserver name"
  }

  assert {
    condition     = alltrue([for r in cloudflare_dns_record.this : r.proxied == false])
    error_message = "mTLS and TLS passthrough cannot go through Cloudflare's proxy"
  }

  assert {
    condition     = join(",", sort(output.workload_cluster_ids)) == "w1,w2" && output.platform_domain == "mc.example.com"
    error_message = "wire.sh configures only the workload clusters through workload_cluster_ids"
  }
}

# The public names do not change when Storage and NATS move out of the Platform; only the address.
run "s3_and_nats_point_at_their_own_clusters" {
  override_resource {
    target = vultr_instance.node["storage"]
    values = { main_ip = "198.51.100.30", internal_ip = "10.0.0.30" }
  }
  override_resource {
    target = vultr_instance.node["nats"]
    values = { main_ip = "198.51.100.40", internal_ip = "10.0.0.40" }
  }

  assert {
    condition     = output.dns_records["s3.mc.example.com"] == "198.51.100.30" && output.dns_records["nats.mc.example.com"] == "198.51.100.40"
    error_message = "s3 and nats must resolve to the Storage and NATS nodes"
  }

  assert {
    condition     = output.dns_records["console.mc.example.com"] == "198.51.100.10"
    error_message = "the Platform's names are on its reserved IP"
  }

  assert {
    condition     = !strcontains(vultr_instance.node["platform"].user_data, "s3.mc.example.com")
    error_message = "Caddy on the Platform must not ask for s3's certificate while the Storage cluster serves it"
  }
}

run "the_custom_domain_probe_resolves_to_every_workload_node" {
  assert {
    condition     = join(",", sort(keys(cloudflare_dns_record.routing_probe))) == "w1,w2"
    error_message = "one A record per workload cluster, none for the Platform, Storage or NATS"
  }

  assert {
    condition     = alltrue([for id, r in cloudflare_dns_record.routing_probe : r.name == "routing-probe.apps.mc.example.com" && r.type == "A" && r.content == output.nodes[id].ip])
    error_message = "each record must give that workload node's address under the probe name"
  }

  assert {
    condition     = alltrue([for r in cloudflare_dns_record.routing_probe : r.proxied == false])
    error_message = "a proxied record would answer with Cloudflare's addresses, not the nodes'"
  }
}

run "every_role_has_its_own_firewall_group" {
  assert {
    condition     = join(",", sort(keys(vultr_firewall_group.node))) == "nats,platform,storage,workload"
    error_message = "one firewall group per role"
  }

  assert {
    condition     = alltrue([for r in vultr_firewall_rule.ingress : r.ip_type == "v4" && r.protocol == "tcp"])
    error_message = "IPv4 TCP rules only (the nodes have no IPv6)"
  }

  assert {
    condition     = alltrue([for i in vultr_instance.node : i.enable_ipv6 == false])
    error_message = "IPv6 stays off: no rule, admin_cidrs or egressDenyCIDRs covers it"
  }
}

run "platform_cross_cluster_ports_are_not_open_to_the_world" {
  assert {
    condition = alltrue([
      for k, r in vultr_firewall_rule.ingress :
      !(r.subnet == "0.0.0.0" && contains(["22", "6443", "8002", "4222"], r.port))
    ])
    error_message = "22, 6443, 8002 and 4222 must never be open to the world"
  }

  assert {
    condition     = join(",", sort([for k, r in vultr_firewall_rule.ingress : k if startswith(k, "platform/8002/")])) == "platform/8002/w1-private,platform/8002/w1-public,platform/8002/w2-private,platform/8002/w2-public"
    error_message = "the workload entryPoint accepts only the workload clusters, by public and private address"
  }

  # The co-located layout's tenant NATS path; the NATS cluster takes it now.
  assert {
    condition     = length([for k, r in vultr_firewall_rule.ingress : k if startswith(k, "platform/4222/")]) == 0
    error_message = "with a NATS cluster, the Platform takes no tenant NATS"
  }

  assert {
    condition = alltrue([
      for k, r in vultr_firewall_rule.ingress : r.subnet_size == 32 if startswith(k, "platform/8002/") || startswith(k, "platform/6443/w")
    ])
    error_message = "peer sources are single addresses"
  }

  assert {
    condition     = contains(keys(vultr_firewall_rule.ingress), "platform/80/world") && contains(keys(vultr_firewall_rule.ingress), "platform/443/world")
    error_message = "the Console, the token endpoints and ACME HTTP-01 need 80 and 443"
  }
}

run "workload_apiserver_is_reachable_only_from_the_platform_and_admin" {
  assert {
    condition     = join(",", sort([for k, r in vultr_firewall_rule.ingress : k if startswith(k, "workload/6443/")])) == "workload/6443/admin-203.0.113.7/32,workload/6443/platform-private,workload/6443/platform-public"
    error_message = "6443 on a workload node: the admin CIDRs and the Platform, nothing else"
  }

  assert {
    condition     = length([for k, r in vultr_firewall_rule.ingress : k if startswith(k, "workload/8002/") || startswith(k, "workload/4222/")]) == 0
    error_message = "a workload node serves no workload entryPoint and no tenant NATS"
  }
}

# ADR-0149: S3 behind Traefik with server TLS, reached by the Platform's services and the tenants'
# Pods. The certificate comes from DNS-01, so nothing needs 80.
run "the_storage_cluster_admits_its_clients_only" {
  assert {
    condition     = join(",", sort([for k, r in vultr_firewall_rule.ingress : k if startswith(k, "storage/443/")])) == "storage/443/admin-203.0.113.7/32,storage/443/platform-private,storage/443/platform-public,storage/443/w1-private,storage/443/w1-public,storage/443/w2-private,storage/443/w2-public"
    error_message = "443 on the Storage node: the Platform, the workload clusters and the admin"
  }

  assert {
    condition     = join(",", sort([for k, r in vultr_firewall_rule.ingress : k if startswith(k, "storage/6443/")])) == "storage/6443/admin-203.0.113.7/32"
    error_message = "no peer talks to the Storage cluster's apiserver"
  }

  assert {
    condition     = join(",", sort([for k, r in vultr_firewall_rule.ingress : k if startswith(k, "storage/") && !startswith(k, "storage/443/")])) == "storage/22/admin-203.0.113.7/32,storage/6443/admin-203.0.113.7/32"
    error_message = "the Platform's Prometheus pulls /federate through the S3 entrance's 443; nothing else is open"
  }

  assert {
    condition     = output.dns_records["federate-storage.mc.example.com"] == output.nodes["storage"].ip
    error_message = "the Platform pulls /federate by a name of the Storage cluster (public certificate)"
  }

  assert {
    condition     = length([for k, r in vultr_firewall_rule.ingress : k if startswith(k, "storage/") && r.subnet == "0.0.0.0"]) == 0
    error_message = "nothing on the Storage node is open to the world"
  }
}

# ADR-0150: NATS straight on the node (no Traefik, no load balancer here), TLS first.
run "the_nats_cluster_admits_its_clients_only" {
  assert {
    condition     = join(",", sort([for k, r in vultr_firewall_rule.ingress : k if startswith(k, "nats/4222/")])) == "nats/4222/admin-203.0.113.7/32,nats/4222/platform-private,nats/4222/platform-public,nats/4222/w1-private,nats/4222/w1-public,nats/4222/w2-private,nats/4222/w2-public"
    error_message = "4222 on the NATS node: pubsub-admin on the Platform, the workload clusters' Pods and the admin"
  }

  assert {
    condition     = join(",", sort([for k, r in vultr_firewall_rule.ingress : k if startswith(k, "nats/") && !startswith(k, "nats/4222/")])) == "nats/22/admin-203.0.113.7/32,nats/443/platform-private,nats/443/platform-public,nats/6443/admin-203.0.113.7/32"
    error_message = "besides clients, the NATS node admits the admin's SSH and apiserver, and the Platform to 443 (its Traefik serves /federate only)"
  }

  assert {
    condition     = output.dns_records["federate-nats.mc.example.com"] == output.nodes["nats"].ip && !contains(keys(output.dns_records), "federate-w1.mc.example.com")
    error_message = "the data clusters, and only they, have a /federate name"
  }
}

run "an_isolated_platform_is_reached_only_by_the_admin_and_itself" {
  variables {
    isolate_platform = true
  }

  # TST-03: nothing from the workload clusters, on any port. 80 and 443 are open to the world
  # otherwise, and the workload clusters pull images from the registry and reach api there.
  assert {
    condition     = join(",", sort([for k, r in vultr_firewall_rule.ingress : k if startswith(k, "platform/")])) == "platform/22/admin-203.0.113.7/32,platform/443/admin-203.0.113.7/32,platform/443/self-private,platform/443/self-public,platform/6443/admin-203.0.113.7/32,platform/80/admin-203.0.113.7/32,platform/80/self-private,platform/80/self-public"
    error_message = "an isolated Platform admits the admin CIDRs and its own addresses only"
  }

  assert {
    condition = alltrue([
      for k, r in vultr_firewall_rule.ingress : r.subnet_size == 32 if startswith(k, "platform/")
    ])
    error_message = "no source of an isolated Platform is wider than one address"
  }

  assert {
    condition     = join(",", sort([for k, r in vultr_firewall_rule.ingress : k if startswith(k, "workload/")])) == "workload/22/admin-203.0.113.7/32,workload/443/world,workload/6443/admin-203.0.113.7/32,workload/6443/platform-private,workload/6443/platform-public,workload/80/world"
    error_message = "isolating the Platform leaves the workload nodes as they are: their public endpoints are what is measured"
  }

  assert {
    condition     = length(vultr_instance.node) == 5 && length(cloudflare_dns_record.this) > 0
    error_message = "isolation changes firewall rules only"
  }
}

run "instances_take_nothing_billed_beyond_the_vm" {
  assert {
    condition     = alltrue([for i in vultr_instance.node : i.backups == "disabled" && i.ddos_protection == false])
    error_message = "no automatic backups and no DDoS protection (both are billed)"
  }

  assert {
    condition     = length(vultr_reserved_ip.platform) == 1 && vultr_instance.node["platform"].reserved_ip_id == vultr_reserved_ip.platform[0].id
    error_message = "the Platform boots on its reserved IP, so its names survive recreating it"
  }

  assert {
    condition     = alltrue([for id, i in vultr_instance.node : i.reserved_ip_id != vultr_reserved_ip.platform[0].id if id != "platform"])
    error_message = "only the Platform has a reserved IP (each counts against the account's limit for 24 hours after release)"
  }

  assert {
    condition     = alltrue([for i in vultr_instance.node : i.vpc_ids == toset([vultr_vpc.this.id]) && i.os_id == 2284])
    error_message = "every node boots Ubuntu 24.04 in the one VPC"
  }

  assert {
    condition     = alltrue([for id, i in vultr_instance.node : i.firewall_group_id == vultr_firewall_group.node[output.nodes[id].role].id])
    error_message = "each node is in its role's firewall group"
  }
}

run "cloud_init_prepares_each_role" {
  assert {
    condition     = alltrue([for i in vultr_instance.node : strcontains(i.user_data, "- anonymous-auth=true")])
    error_message = "k3s turns anonymous auth off by default; without it no peer can read the issuer discovery and JWKS"
  }

  assert {
    condition     = alltrue([for i in vultr_instance.node : strcontains(i.user_data, "oidc-discovery-anonymous")])
    error_message = "every cluster's issuer discovery and JWKS are anonymous-readable (peers only, by firewall)"
  }

  assert {
    condition     = strcontains(vultr_instance.node["w1"].user_data, "service-account-issuer=https://kubernetes.default.svc.w1") && !strcontains(vultr_instance.node["platform"].user_data, "service-account-issuer=")
    error_message = "workload clusters get a per-cluster issuer; the Platform keeps the default"
  }

  assert {
    condition     = !strcontains(vultr_instance.node["storage"].user_data, "service-account-issuer=") && !strcontains(vultr_instance.node["nats"].user_data, "service-account-issuer=")
    error_message = "no tenant Pod runs on the Storage or NATS cluster, so they keep the default issuer"
  }

  # wire.sh appends `authentication-config` to the end of config.yaml; that is only valid while the
  # kube-apiserver-arg list is the last key of the block.
  assert {
    condition     = strcontains(vultr_instance.node["w1"].user_data, "service-account-issuer=https://kubernetes.default.svc.w1\n\n  # ")
    error_message = "kube-apiserver-arg must stay the last key of a workload's k3s config.yaml (wire.sh appends to it)"
  }

  assert {
    condition     = alltrue([for i in vultr_instance.node : strcontains(i.user_data, "GVISOR_RELEASE='20260921.0'")])
    error_message = "gVisor is downloaded for the node's own architecture"
  }

  assert {
    condition     = alltrue([for i in vultr_instance.node : strcontains(i.user_data, "ufw disable") && !strcontains(i.user_data, "-j REJECT")])
    error_message = "the image's ufw is turned off (the firewall groups are the firewall); OCI's iptables cleanup is gone"
  }

  assert {
    condition     = alltrue([for i in vultr_instance.node : strcontains(i.user_data, "- name: ubuntu") && strcontains(i.user_data, "      - ssh-ed25519 AAAA test") && strcontains(i.user_data, "disable_root: true")])
    error_message = "wire.sh logs in as ubuntu with sudo; Vultr's images log in as root"
  }

  assert {
    condition     = alltrue([for n in ["console", "api", "hydra", "registry", "mcp"] : strcontains(vultr_instance.node["platform"].user_data, "${n}.mc.example.com")])
    error_message = "Caddy on the Platform terminates TLS for the web entryPoint's public names"
  }

  assert {
    condition     = strcontains(vultr_instance.node["platform"].user_data, "reverse_proxy 127.0.0.1:8000") && alltrue([for id in ["w1", "storage", "nats"] : !strcontains(vultr_instance.node[id].user_data, "caddy")])
    error_message = "Caddy runs on the Platform only (the other nodes' ports belong to Traefik or NATS)"
  }

  # The image's own apt runs at first boot and holds /var/lib/apt/lists/lock, which
  # DPkg::Lock::Timeout does not wait for.
  assert {
    condition     = alltrue([for i in vultr_instance.node : strcontains(i.user_data, "until apt-get -o DPkg::Lock::Timeout=300 update; do")])
    error_message = "apt-get update must be retried while the first boot's apt holds the lists lock"
  }
}

# The metadata service serves user_data to the node (and possibly its Pods), so it carries no secret.
run "user_data_holds_no_secret" {
  assert {
    condition     = alltrue([for i in vultr_instance.node : !strcontains(lower(i.user_data), "token") && !strcontains(i.user_data, "PRIVATE KEY") && !strcontains(lower(i.user_data), "password:")])
    error_message = "k3s tokens, keys and credentials are handed over by wire.sh, never through user_data"
  }
}

run "every_cluster_encrypts_secrets_at_rest" {
  assert {
    condition     = alltrue([for id, node in vultr_instance.node : strcontains(node.user_data, "secrets-encryption: true")])
    error_message = "k3s must start with secrets-encryption."
  }
}

# Caddy is the part of the bootstrap that only a Platform node runs; if it ran before k3s, its
# failure would leave the node without a cluster.
run "caddy_is_installed_after_k3s" {
  assert {
    condition     = can(regex("(?s)INSTALL_K3S_VERSION=.*github\\.com/caddyserver/caddy/releases", vultr_instance.node["platform"].user_data))
    error_message = "install k3s before Caddy"
  }
}

# Phase 1c checks the VM's assumptions with two small nodes of this same definition.
run "two_small_workload_nodes_can_be_planned_alone" {
  variables {
    clusters = {
      w1 = { plan = "vc2-1c-1gb" }
      w2 = { plan = "vc2-1c-1gb" }
    }
  }

  assert {
    condition     = join(",", sort(keys(output.nodes))) == "w1,w2" && length(vultr_reserved_ip.platform) == 0
    error_message = "exactly two nodes, and no reserved IP"
  }

  assert {
    condition     = !contains(keys(output.dns_records), "console.mc.example.com") && !contains(keys(output.dns_records), "s3.mc.example.com") && contains(keys(output.dns_records), "api-w2.mc.example.com")
    error_message = "without a Platform there are no Platform names"
  }

  assert {
    condition     = length([for k, r in vultr_firewall_rule.ingress : k if strcontains(k, "platform")]) == 0
    error_message = "there is no Platform to admit"
  }
}

run "open_admin_cidr_is_refused" {
  command = plan
  variables {
    admin_cidrs = ["0.0.0.0/0"]
  }
  expect_failures = [var.admin_cidrs]
}

run "open_ipv6_admin_cidr_is_refused" {
  command = plan
  variables {
    admin_cidrs = ["203.0.113.7/32", "::/0"]
  }
  expect_failures = [var.admin_cidrs]
}

run "wide_admin_cidr_is_refused" {
  command = plan
  variables {
    admin_cidrs = ["0.0.0.0/1"]
  }
  expect_failures = [var.admin_cidrs]
}

run "arm64_is_refused" {
  command = plan
  variables {
    clusters = {
      w1 = { plan = "vc2-2c-4gb", arch = "arm64" }
    }
  }
  expect_failures = [var.clusters]
}

run "a_costlier_plan_type_is_refused" {
  command = plan
  variables {
    clusters = {
      w1 = { plan = "vhf-2c-4gb" }
    }
  }
  expect_failures = [var.clusters]
}

run "default_cluster_id_is_refused" {
  command = plan
  variables {
    clusters = {
      default = { plan = "vc2-2c-4gb" }
    }
  }
  expect_failures = [var.clusters]
}

run "the_platform_role_belongs_to_the_platform_key" {
  command = plan
  variables {
    clusters = {
      main = { role = "platform", plan = "vc2-6c-16gb" }
    }
  }
  expect_failures = [var.clusters]
}

run "a_second_storage_cluster_is_refused" {
  command = plan
  variables {
    clusters = {
      storage  = { role = "storage", plan = "vc2-2c-4gb" }
      storage2 = { role = "storage", plan = "vc2-2c-4gb" }
    }
  }
  expect_failures = [var.clusters]
}

run "unknown_role_is_refused" {
  command = plan
  variables {
    clusters = {
      w1 = { role = "data", plan = "vc2-2c-4gb" }
    }
  }
  expect_failures = [var.clusters]
}

run "s3_cannot_be_listed_as_a_platform_name" {
  command = plan
  variables {
    platform_public_names = ["console", "s3"]
  }
  expect_failures = [var.platform_public_names]
}

run "pinned_versions_match_the_dev_cluster" {
  command = plan
  assert {
    condition     = strcontains(file("${path.module}/../../dev/cluster/versions.env"), "CILIUM_VERSION=${var.cilium_version}\n") && strcontains(file("${path.module}/../../dev/cluster/versions.env"), "GVISOR_RELEASE=${var.gvisor_release}\n")
    error_message = "cilium_version / gvisor_release drifted from deploy/dev/cluster/versions.env (ADR-0089)"
  }

  assert {
    condition     = strcontains(file("${path.module}/../../dev/cluster/versions.env"), "KIND_NODE_IMAGE=kindest/node:${regex("^v[0-9]+\\.[0-9]+\\.", var.k3s_version)}")
    error_message = "k3s_version's Kubernetes minor drifted from KIND_NODE_IMAGE (ADR-0089)"
  }
}

run "a_bare_node_gets_no_k3s_and_is_left_out_of_the_wiring" {
  variables {
    clusters = {
      platform = { role = "platform", plan = "vc2-6c-16gb" }
      storage  = { role = "storage", plan = "vc2-2c-4gb" }
      nats     = { role = "nats", plan = "vc2-2c-4gb" }
      w1       = { plan = "vc2-4c-8gb" }
      bare     = { plan = "vc2-4c-8gb", bare = true }
    }
  }

  assert {
    condition     = !strcontains(vultr_instance.node["bare"].user_data, "minerva-k3s-install") && strcontains(vultr_instance.node["bare"].user_data, "- name: ubuntu")
    error_message = "a bare node boots a plain Ubuntu with the login user only: `create` installs k3s over SSH"
  }

  assert {
    condition     = strcontains(vultr_instance.node["platform"].user_data, "minerva-k3s-install")
    error_message = "the Platform keeps its cloud-init"
  }

  assert {
    condition     = join(",", output.workload_cluster_ids) == "w1" && output.nodes["bare"].bare && !output.nodes["platform"].bare
    error_message = "the wiring configures nodes with k3s from cloud-init only, so bare nodes are not in workload_cluster_ids"
  }

  assert {
    condition     = contains(keys(output.dns_records), "api-bare.mc.example.com") && contains(keys(output.dns_records), "*.bare.apps.mc.example.com")
    error_message = "a bare node gets the names of a workload cluster"
  }

  assert {
    condition     = contains(keys(vultr_firewall_rule.ingress), "platform/6443/bare-public") && contains(keys(vultr_firewall_rule.ingress), "storage/443/bare-public") && contains(keys(vultr_firewall_rule.ingress), "nats/4222/bare-public")
    error_message = "a bare node follows the workload network rules: `join` then `verify` reaches the Platform and the Storage and NATS entrances"
  }
}

run "the_platform_cannot_be_bare" {
  variables {
    clusters = {
      platform = { role = "platform", plan = "vc2-6c-16gb", bare = true }
    }
  }
  command         = plan
  expect_failures = [var.clusters]
}

run "a_storage_node_cannot_be_bare" {
  variables {
    clusters = {
      storage = { role = "storage", plan = "vc2-2c-4gb", bare = true }
    }
  }
  command         = plan
  expect_failures = [var.clusters]
}

# The VPC address may come back empty (Phase 1c): the peer's VPC side then falls back to the VPC.
run "a_missing_vpc_address_admits_the_vpc_instead_of_failing" {
  override_resource {
    target = vultr_instance.node["w1"]
    values = { main_ip = "198.51.100.21", internal_ip = "" }
  }

  assert {
    condition     = vultr_firewall_rule.ingress["platform/8002/w1-private"].subnet == "10.0.0.0" && vultr_firewall_rule.ingress["platform/8002/w1-private"].subnet_size == 24
    error_message = "an empty internal_ip must become the VPC's range, not an empty subnet"
  }

  assert {
    condition     = vultr_firewall_rule.ingress["platform/8002/w1-public"].subnet == "198.51.100.21" && vultr_firewall_rule.ingress["platform/8002/w1-public"].subnet_size == 32
    error_message = "the public side stays one address"
  }
}
