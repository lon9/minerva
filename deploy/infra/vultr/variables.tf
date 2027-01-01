variable "region" {
  description = "Vultr region of every node (one region, one VPC). nrt is Tokyo."
  type        = string
  default     = "nrt"
}

variable "domain_zone" {
  description = "Cloudflare zone (registered domain) that holds every record, e.g. example.com."
  type        = string
}

variable "cloudflare_zone_id" {
  description = "Cloudflare zone id of domain_zone (dashboard: zone overview). The API token needs only Zone > DNS > Edit on that zone."
  type        = string
}

variable "platform_domain" {
  description = "Domain of this test installation, inside domain_zone (e.g. minerva-test.example.com). Platform names are <name>.<platform_domain>; tenant apps are <slug>.<cluster id>.apps.<platform_domain> (ADR-0080)."
  type        = string

  validation {
    condition     = endswith(var.platform_domain, var.domain_zone)
    error_message = "platform_domain must be the zone itself or a name inside it."
  }
}

variable "admin_cidrs" {
  description = "Source CIDRs allowed to reach SSH (22) and each kube-apiserver (6443) from outside, e.g. [\"203.0.113.7/32\"]. Required: there is no default. IPv4 only, /24 or narrower."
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

# One cluster = one node = one architecture (ADR-0144). The key "platform" is the Platform; every
# other key is its name in the cluster registry and its DNS label. role says what the cluster holds:
# the Platform, the dedicated Storage cluster (SeaweedFS behind Traefik, ADR-0149), the dedicated
# Tenant NATS cluster (ADR-0150), or a workload cluster. Vultr has no arm64, so every node is amd64.
variable "clusters" {
  description = "Nodes by cluster id. Add w2 and the bare node only for the part of the window that uses them; removing a key and applying destroys that node."
  type = map(object({
    role = optional(string, "workload")
    # A Vultr plan id (GET /v2/plans), e.g. vc2-2c-4gb. Regular Performance only (README, costs).
    plan = string
    arch = optional(string, "amd64")
    # A bare node is a plain Ubuntu VM with no cloud-init: nothing is installed. It is for checking
    # `minerva-operator clusters create`, which installs k3s, Cilium and gVisor over SSH. It gets
    # the workload network rules, DNS names and address, but it is not a node the wiring configures.
    bare = optional(bool, false)
  }))
  # Hourly prices from GET /v2/plans (2026-12-10): vc2-6c-16gb $0.110, vc2-4c-8gb $0.055,
  # vc2-2c-4gb $0.027. The four nodes below are about $0.22 an hour together.
  default = {
    platform = { role = "platform", plan = "vc2-6c-16gb" }
    storage  = { role = "storage", plan = "vc2-2c-4gb" }
    nats     = { role = "nats", plan = "vc2-2c-4gb" }
    w1       = { plan = "vc2-4c-8gb" }
  }

  validation {
    condition     = length(var.clusters) > 0 && alltrue([for id in keys(var.clusters) : id != "default" && can(regex("^[a-z][a-z0-9]{0,9}$", id))])
    error_message = "Cluster ids are lowercase alphanumeric DNS labels of at most 10 characters starting with a letter; \"default\" is the Platform's seeded registry row."
  }

  validation {
    condition     = alltrue([for c in values(var.clusters) : contains(["platform", "storage", "nats", "workload"], c.role)])
    error_message = "role is one of platform, storage, nats, workload."
  }

  validation {
    condition     = alltrue([for id, c in var.clusters : (id == "platform") == (c.role == "platform")])
    error_message = "The Platform is the key \"platform\" (wire.sh reads nodes.platform), and only it has role platform."
  }

  validation {
    condition     = length([for c in values(var.clusters) : c if c.role == "storage"]) <= 1 && length([for c in values(var.clusters) : c if c.role == "nats"]) <= 1
    error_message = "At most one Storage cluster and one NATS cluster (one cell, one Tenant NATS)."
  }

  validation {
    condition     = alltrue([for c in values(var.clusters) : c.arch == "amd64"])
    error_message = "Vultr has no arm64 plans: every node is amd64 (ADR-0144)."
  }

  validation {
    condition     = alltrue([for c in values(var.clusters) : !c.bare || c.role == "workload"])
    error_message = "Only a workload cluster can be bare: the Platform, Storage and NATS nodes install k3s through cloud-init."
  }

  validation {
    condition     = alltrue([for c in values(var.clusters) : can(regex("^vc2-", c.plan))])
    error_message = "Use a Regular Performance (vc2-*) plan; the faster types cost more and this environment does not need them."
  }
}

variable "acme_email" {
  description = "Contact address of the ACME account Caddy opens for the Platform's web certificates."
  type        = string
}

variable "caddy_acme_ca" {
  description = "ACME directory Caddy uses. Empty is Let's Encrypt production; set the staging directory (https://acme-staging-v02.api.letsencrypt.org/directory) while rebuilding often, to stay under the rate limits."
  type        = string
  default     = ""
}

variable "os_name" {
  description = "Name of the Vultr OS image every node boots (GET /v2/os). Ubuntu 24.04 is id 2284 on 2026-12-10; the id is looked up by this name."
  type        = string
  default     = "Ubuntu 24.04 LTS x64"
}

# Versions: keep in step with deploy/dev/cluster/versions.env (ADR-0089). A test fails when they drift.
variable "k3s_version" {
  description = "k3s release; its Kubernetes minor must equal KIND_NODE_IMAGE's in deploy/dev/cluster/versions.env."
  type        = string
  default     = "v1.37.0+k3s1"
}

variable "cilium_version" {
  description = "Cilium chart version (CILIUM_VERSION in deploy/dev/cluster/versions.env)."
  type        = string
  default     = "1.20.2"
}

variable "gvisor_release" {
  description = "gVisor release (GVISOR_RELEASE in deploy/dev/cluster/versions.env); RuntimeClass gvisor runs tenant Pods (ADR-0081)."
  type        = string
  default     = "20260921.0"
}

variable "caddy_version" {
  description = "Caddy release installed on the Platform node (without the leading v)."
  type        = string
  default     = "2.11.9"
}

variable "platform_public_names" {
  description = "Public names of the Platform (A records under platform_domain). Which of them Traefik answers is decided by the Helm values, not here. s3 and nats are not among them: they point at the Storage and NATS clusters when those exist, and at the Platform otherwise."
  type        = list(string)
  default     = ["console", "api", "hydra", "registry", "mcp", "iam-authz", "otlp", "workload"]

  validation {
    condition     = !contains(var.platform_public_names, "s3") && !contains(var.platform_public_names, "nats")
    error_message = "s3 and nats follow the Storage and NATS clusters (main.tf); do not list them here."
  }
}

variable "platform_tls_names" {
  description = "The subset of platform_public_names that browsers and registry clients reach on 443: Caddy on the node gets their certificates (HTTP-01) and forwards to Traefik's web entryPoint. iam-authz, otlp and workload are TLS ports of Traefik itself. s3 is added while there is no Storage cluster."
  type        = list(string)
  default     = ["console", "api", "hydra", "registry", "mcp"]

  validation {
    condition     = length(var.platform_tls_names) > 0
    error_message = "Caddy needs at least one name."
  }
}

# The dedicated clusters have no Caddy: Traefik and NATS itself terminate TLS with cert-manager
# certificates from ACME DNS-01 (Cloudflare), so they need no port 80. The Platform's Prometheus
# pulls /federate from each through that cluster's Traefik on 443 (federate-<id>.<domain>, public
# certificate, an IP allow-list of the Platform's addresses); on the NATS cluster that Traefik
# carries monitoring only, the NATS data path stays without it (ADR-0150). User's decision, 2026-12-10.
variable "nats_client_port" {
  description = "Port the Tenant NATS cluster takes on its node with a hostPort for clients (TLS first; a NodePort would be outside 30000-32767 or change the URL). nats.<domain>:<this> is pubsub-admin's natsURL and publicNATSURL."
  type        = number
  default     = 4222
}

variable "dns_ttl" {
  description = "TTL of every record, in seconds (1 = automatic)."
  type        = number
  default     = 300
}

variable "isolate_platform" {
  description = "Refuse new connections from the workload clusters to the Platform: its firewall group then admits the admin CIDRs (22, 6443, 80, 443) and its own addresses (80, 443) only. Pass it with -var; a plain apply restores the rules. On Vultr established connections keep passing and a firewall group does not filter traffic inside the VPC (Phase 1c), so stop the Platform instance for TST-03 (README)."
  type        = bool
  default     = false
}

variable "tags" {
  description = "Extra tags on every instance."
  type        = list(string)
  default     = []
}
