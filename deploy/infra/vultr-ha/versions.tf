terraform {
  required_version = ">= 1.9"

  required_providers {
    vultr = {
      source  = "vultr/vultr"
      version = "~> 2.34"
    }
    cloudflare = {
      source  = "cloudflare/cloudflare"
      version = "~> 5.29"
    }
  }
}

# Credentials never come from files in this directory: Vultr reads VULTR_API_KEY (the key also needs
# the workstation's address on its access list), Cloudflare reads CLOUDFLARE_API_TOKEN.
provider "vultr" {}

provider "cloudflare" {}
