terraform {
  required_version = ">= 1.9"

  required_providers {
    vultr = {
      source  = "vultr/vultr"
      version = "~> 2.34"
    }
    random = {
      source  = "hashicorp/random"
      version = "~> 3.7"
    }
  }
}

# Credentials never come from files in this directory: Vultr reads VULTR_API_KEY (the key also needs
# the workstation's address on its access list).
provider "vultr" {}

