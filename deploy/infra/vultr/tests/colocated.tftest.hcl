# The co-located layout (OCI's): no Storage or NATS cluster, so the Platform serves s3 and nats.
# A file of its own, so that it has its own state: user_data is in ignore_changes, and a Platform
# node kept from a run of network.tftest.hcl would keep that run's Caddyfile.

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
}

run "without_dedicated_clusters_the_platform_serves_s3_and_nats" {
  variables {
    clusters = {
      platform = { role = "platform", plan = "vc2-6c-16gb" }
      w1       = { plan = "vc2-4c-8gb" }
    }
  }

  assert {
    condition     = output.dns_records["s3.mc.example.com"] == output.nodes["platform"].ip && output.dns_records["nats.mc.example.com"] == output.nodes["platform"].ip
    error_message = "with no Storage or NATS cluster, s3 and nats stay on the Platform"
  }

  assert {
    condition     = strcontains(vultr_instance.node["platform"].user_data, "s3.mc.example.com")
    error_message = "Caddy terminates s3 while the Platform serves it"
  }

  assert {
    condition     = length([for k, r in vultr_firewall_rule.ingress : k if startswith(k, "platform/4222/")]) == 2
    error_message = "without a NATS cluster, the Platform's Traefik takes tenant NATS from the workload clusters"
  }
}

