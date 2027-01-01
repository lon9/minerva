# Offline checks (no credentials): `tofu test`. Providers are mocked.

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
  mock_resource "vultr_load_balancer" {
    defaults = {
      id   = "lb-test"
      ipv4 = "198.51.100.30"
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
  domain_zone          = "example.com"
  cloudflare_zone_id   = "zone"
  platform_domain      = "ha.example.com"
  admin_cidrs          = ["203.0.113.7/32"]
  ssh_public_key       = "ssh-ed25519 AAAA test"
  management_cert_file = "tests/fake.crt"
  management_key_file  = "tests/fake.key"
  outside              = false # terraform.tfvars, which `tofu test` also reads, may turn it on
}

run "layout" {
  assert {
    condition     = length(vultr_instance.node) == 3 && output.layout == "combined" && length(output.workload_cluster_ids) == 0
    error_message = "wire.sh takes three servers of the combined layout, and no workload cluster"
  }

  assert {
    condition     = [for s in output.servers : s.name] == ["n1", "n2", "n3"] && alltrue([for s in output.servers : s.private_ip != "" && startswith(s.ssh, "ubuntu@")])
    error_message = "every server has a name, an SSH target and the address the others reach"
  }

  assert {
    condition     = toset([for r in vultr_firewall_rule.admin : r.port]) == toset(["22", "6443"]) && alltrue([for r in vultr_firewall_rule.admin : r.subnet == "203.0.113.7"])
    error_message = "nothing but SSH and the apiserver on the nodes' public side, from the administrators only"
  }

  assert {
    condition     = vultr_load_balancer.management.vpc == "vpc-test" && vultr_load_balancer.tenant.vpc == "vpc-test"
    error_message = "the load balancers reach the nodes over the VPC: the public side admits no web port"
  }

  assert {
    condition     = !vultr_load_balancer.management.proxy_protocol && vultr_load_balancer.tenant.proxy_protocol
    error_message = "the PROXY protocol on the tenant load balancer only (values/combined_test.go: Traefik's web entryPoint does not take it)"
  }

  assert {
    condition     = [for r in vultr_load_balancer.management.forwarding_rules : "${r.frontend_protocol}/${r.frontend_port}>${r.backend_protocol}/${r.backend_port}"] == ["https/443>http/8000"]
    error_message = "TLS ends at the management load balancer, in front of Traefik's web entryPoint"
  }

  assert {
    condition     = toset([for r in vultr_load_balancer.tenant.forwarding_rules : "${r.frontend_protocol}/${r.frontend_port}>${r.backend_protocol}/${r.backend_port}"]) == toset(["tcp/443>tcp/443", "tcp/80>tcp/80"])
    error_message = "tenant TLS passes through"
  }

  assert {
    condition     = alltrue([for s in vultr_load_balancer.management.ssl : strcontains(s.certificate, "TEVBRg==") && !strcontains(s.certificate, "Q0hBSU4=") && strcontains(s.chain, "Q0hBSU4=")])
    error_message = "the leaf and its chain go in their own fields"
  }

  assert {
    condition     = toset(keys(cloudflare_dns_record.this)) == toset(["api.ha.example.com", "console.ha.example.com", "hydra.ha.example.com", "mcp.ha.example.com", "registry.ha.example.com", "s3.ha.example.com", "*.apps.ha.example.com", "api-platform.ha.example.com"])
    error_message = "the names of production-install.md, and no wildcard over the whole domain"
  }

  assert {
    condition     = alltrue([for i in vultr_instance.node : can(yamldecode(i.user_data)) && strcontains(i.user_data, "ufw disable") && strcontains(i.user_data, "multipathd") && !i.enable_ipv6])
    error_message = "cloud-init parses, opens the host firewall, and there is no IPv6 (the rules are IPv4 only)"
  }
}

run "no_outside_server_by_default" {
  assert {
    condition     = length(vultr_instance.outside) == 0 && length(vultr_firewall_rule.outside) == 0 && output.outside == null
    error_message = "a real installation keeps its backups and its monitor with another provider"
  }
}

run "outside_server" {
  variables {
    outside = true
  }

  assert {
    condition     = length(vultr_instance.outside[0].vpc_ids) == 0 && vultr_instance.outside[0].firewall_group_id == vultr_firewall_group.outside[0].id
    error_message = "it is outside the nodes' VPC, whose traffic no firewall group filters"
  }

  assert {
    condition     = [for s in output.servers : s.name] == ["n1", "n2", "n3"] && length(vultr_load_balancer.management.attached_instances) == 3 && length(vultr_load_balancer.tenant.attached_instances) == 3
    error_message = "it is no node: wire.sh would install k3s on it"
  }

  assert {
    condition = toset([for r in vultr_firewall_rule.outside : "${r.port} ${r.subnet}/${r.subnet_size}"]) == toset([
      "22 203.0.113.7/32", "443 203.0.113.7/32", "443 198.51.100.20/32",
    ]) && length(vultr_firewall_rule.outside) == 5
    error_message = "SSH from the administrators, HTTPS from them and from each node, and nothing else"
  }

  assert {
    condition     = output.outside.host == "backup.ha.example.com" && cloudflare_dns_record.this["backup.ha.example.com"].content == vultr_instance.outside[0].main_ip
    error_message = "the name its certificate is for points at it"
  }

  assert {
    condition     = can(yamldecode(vultr_instance.outside[0].user_data)) && strcontains(vultr_instance.outside[0].user_data, "docker-compose-v2") && !vultr_instance.outside[0].enable_ipv6
    error_message = "cloud-init parses and installs what outside/install.sh runs"
  }
}

run "an_even_number_of_servers_is_refused" {
  command = plan
  variables {
    servers = ["n1", "n2", "n3", "n4"]
  }
  expect_failures = [var.servers]
}

run "a_small_plan_is_refused" {
  command = plan
  variables {
    plan = "vc2-4c-8gb"
  }
  expect_failures = [var.plan]
}

run "the_whole_internet_is_no_administrator" {
  command = plan
  variables {
    admin_cidrs = ["0.0.0.0/0"]
  }
  expect_failures = [var.admin_cidrs]
}
