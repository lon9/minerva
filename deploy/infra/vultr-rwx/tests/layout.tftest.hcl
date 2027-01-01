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
}

mock_provider "random" {}

variables {
  admin_cidrs    = ["203.0.113.7/32"]
  ssh_public_key = "ssh-ed25519 AAAA test"
}

run "default_layout" {
  command = plan

  assert {
    condition     = output.server == "s1"
    error_message = "The server is the first storage node by name."
  }

  assert {
    condition     = length(vultr_instance.agent) == 3 && contains(keys(vultr_instance.agent), "c1") && !contains(keys(vultr_instance.agent), "s1")
    error_message = "Every node but the server is an agent, the client included."
  }

  assert {
    condition     = length(vultr_firewall_rule.admin) == 2 && length(vultr_firewall_rule.vpc) == 2
    error_message = "SSH and the apiserver from the admin only; every port between the VPC's nodes."
  }
}

run "cloud_config_parses" {
  command = apply

  # The rendered user_data is YAML (a cloud-config) whatever the node.
  assert {
    condition     = can(yamldecode(vultr_instance.server.user_data)) && can(yamldecode(vultr_instance.agent["c1"].user_data))
    error_message = "user_data must parse as YAML."
  }

  assert {
    condition     = strcontains(vultr_instance.server.user_data, "INSTALL_K3S_EXEC=server") && !strcontains(vultr_instance.server.user_data, "K3S_URL")
    error_message = "The server installs k3s as a server, with no join URL."
  }

  assert {
    condition     = strcontains(vultr_instance.agent["s2"].user_data, "K3S_URL='https://10.0.0.20:6443'") && strcontains(vultr_instance.agent["s2"].user_data, "INSTALL_K3S_EXEC=agent")
    error_message = "An agent joins the server's VPC address."
  }

  assert {
    condition     = strcontains(vultr_instance.agent["s2"].user_data, "node.longhorn.io/create-default-disk=true") && !strcontains(vultr_instance.agent["c1"].user_data, "create-default-disk")
    error_message = "Only storage nodes are labelled to hold replicas."
  }

  assert {
    condition     = strcontains(vultr_instance.server.user_data, "open-iscsi nfs-common") && strcontains(vultr_instance.server.user_data, "198.51.100.10")
    error_message = "Longhorn's node requirements, and the reserved IP as a tls-san."
  }
}

run "needs_a_storage_node" {
  command = plan

  variables {
    nodes = {
      c1 = { role = "client", plan = "vc2-2c-4gb" }
    }
  }

  expect_failures = [var.nodes]
}
