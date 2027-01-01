variable "region" {
  description = "Vultr region of every node (one region, one VPC). nrt is Tokyo."
  type        = string
  default     = "nrt"
}

variable "admin_cidrs" {
  description = "Source CIDRs allowed to reach SSH (22) and the kube-apiserver (6443), e.g. [\"203.0.113.7/32\"]. IPv4, /24 or narrower."
  type        = list(string)

  validation {
    condition = length(var.admin_cidrs) > 0 && alltrue([
      for c in var.admin_cidrs : can(cidrnetmask(c)) && try(tonumber(split("/", c)[1]), 0) >= 24
    ])
    error_message = "admin_cidrs must list at least one IPv4 CIDR of /24 or narrower (never the whole internet)."
  }
}

variable "ssh_public_key" {
  description = "Public key installed on every node (login user: ubuntu)."
  type        = string
}

# Hourly prices from GET /v2/plans (2026-12-10): vc2-4c-8gb $0.055, vc2-2c-4gb $0.027. The default
# below is three storage nodes and one client, about $0.14 an hour together.
variable "nodes" {
  description = "Nodes by name. role storage: a Longhorn node that holds replicas (the first key in sort order runs the k3s server); role client: runs the test Pods only, no replicas."
  type = map(object({
    role = string
    plan = string
  }))
  default = {
    s1 = { role = "storage", plan = "vc2-2c-4gb" }
    s2 = { role = "storage", plan = "vc2-2c-4gb" }
    s3 = { role = "storage", plan = "vc2-2c-4gb" }
    c1 = { role = "client", plan = "vc2-4c-8gb" }
  }

  validation {
    condition     = alltrue([for id, n in var.nodes : can(regex("^[a-z][a-z0-9]{0,9}$", id)) && contains(["storage", "client"], n.role) && can(regex("^vc2-", n.plan))])
    error_message = "Node names are short lowercase DNS labels; role is storage or client; use a Regular Performance (vc2-*) plan."
  }

  validation {
    condition     = length([for n in values(var.nodes) : n if n.role == "storage"]) >= 1
    error_message = "At least one storage node: the first storage node runs the k3s server."
  }
}

variable "os_name" {
  type    = string
  default = "Ubuntu 24.04 LTS x64"
}

variable "k3s_version" {
  type    = string
  default = "v1.37.0+k3s1"
}

variable "gvisor_release" {
  type    = string
  default = "20260921.0"
}
