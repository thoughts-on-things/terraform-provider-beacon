terraform {
  required_providers {
    beacon = {
      source = "thoughts-on-things/beacon"
    }
  }
}

provider "beacon" {}

variable "motd" {
  type = string
}

resource "beacon_config" "test" {
  loadouts = {
    active = "e2e"
    items = {
      e2e = {
        world_name = "world"
        env = {
          TYPE                     = "PAPER"
          VERSION                  = "26.3"
          MOTD                     = var.motd
          PAUSE_WHEN_EMPTY_SECONDS = "60"
        }
      }
    }
  }

  backups = {
    schedule = { enabled = true, frequency = "6h", keep_daily = 7 }
  }

  map = {
    nether_ceiling = "none"
  }
}

data "beacon_config" "live" {
  depends_on = [beacon_config.test]
}

output "motd" {
  value = data.beacon_config.live.loadouts.items["e2e"].env["MOTD"]
}
