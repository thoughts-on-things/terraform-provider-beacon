resource "beacon_config" "survival" {
  loadouts = {
    active = "survival"
    items = {
      survival = {
        world_name = "world"
        env = {
          TYPE                     = "FABRIC"
          VERSION                  = "26.3"
          MEMORY                   = "6G"
          PAUSE_WHEN_EMPTY_SECONDS = "60"
        }
        mods = ["lithium", "chunky", "curseforge:jei:5101366"]
      }
    }
  }

  backups = {
    schedule = {
      enabled     = true
      frequency   = "6h"
      keep_daily  = 7
      keep_weekly = 4
    }
  }

  chat = {
    announcer = {
      enabled          = true
      interval_minutes = 30
      message          = "Join our Discord at example.com/discord"
    }
  }
}
