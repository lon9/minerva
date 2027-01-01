variable "region" {
  description = "Vultr region of the nodes and the load balancers (one region, one VPC). nrt is Tokyo."
  type        = string
  default     = "nrt"
}

variable "domain_zone" {
  description = "Cloudflare zone (registered domain) that holds every record, e.g. example.com."
  type        = string
}

variable "cloudflare_zone_id" {
  description = "Cloudflare zone id of domain_zone. The API token needs only Zone > DNS > Edit on that zone."
  type        = string
}

variable "platform_domain" {
  description = "Domain of this installation, inside domain_zone (e.g. minerva-ha.example.com)."
  type        = string

  validation {
    condition     = var.platform_domain == var.domain_zone || endswith(var.platform_domain, ".${var.domain_zone}")
    error_message = "platform_domain must be the zone itself or a name inside it."
  }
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

variable "servers" {
  description = "Node names. An odd number, at least 3: all of them are k3s servers with embedded etcd. The first name in sort order starts the cluster, and api-platform.<domain> points at it."
  type        = set(string)
  default     = ["n1", "n2", "n3"]

  validation {
    condition     = length(var.servers) >= 3 && length(var.servers) % 2 == 1 && alltrue([for n in var.servers : can(regex("^[a-z][a-z0-9]{0,9}$", n))])
    error_message = "An odd number of servers, at least 3, named with short lowercase DNS labels."
  }
}

# GET /v2/plans, 2026-12-25: vhp-8c-16gb-intel (NVMe; -amd costs the same and was sold out in nrt) $0.132 an hour, vc2-6c-16gb (SSD) $0.110. NVMe because
# etcd fell behind and k3s kept restarting on a disk with 18 ms synchronous writes.
variable "plan" {
  description = "Vultr plan of every node. The Platform alone requests about 18 GiB of memory, which two nodes must hold when one stops: 16 GiB each is the least."
  type        = string
  default     = "vhp-8c-16gb-intel"

  validation {
    condition     = can(regex("-(16|24|32|48|64|96)gb", var.plan))
    error_message = "Use a plan with at least 16 GiB of memory."
  }
}

variable "management_cert_file" {
  description = "PEM file with the management load balancer's certificate, its chain after it (README, Certificate)."
  type        = string
}

variable "management_key_file" {
  description = "PEM file with that certificate's private key. It also ends up in the Tofu state: keep the state on this machine and delete it with the environment."
  type        = string
}

variable "os_name" {
  type    = string
  default = "Ubuntu 24.04 LTS x64"
}

variable "dns_ttl" {
  description = "TTL of every record, in seconds."
  type        = number
  default     = 120
}

variable "outside" {
  description = "Also create the server that stands in for the off-cluster S3 and monitoring providers (outside.tf). For a rehearsal only."
  type        = bool
  default     = false
}

# GET /v2/plans, 2026-12-25: $0.027 an hour, 80 GB.
variable "outside_plan" {
  description = "Vultr plan of that server."
  type        = string
  default     = "vc2-2c-4gb"
}
