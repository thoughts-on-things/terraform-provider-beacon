terraform {
  required_providers {
    beacon = {
      source  = "thoughts-on-things/beacon"
      version = "~> 0.1"
    }
  }
}

# The token comes from the BEACON_API_TOKEN environment variable.
provider "beacon" {
  url = "https://mc.example.com"
}
