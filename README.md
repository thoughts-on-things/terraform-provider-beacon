# Beacon provider for OpenTofu and Terraform

Manage a [Beacon](https://beacon-mc.io) Minecraft server from code: the loadout it runs and its mods, backups, the map and chat announcements.

```terraform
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
        mods = ["lithium", "chunky"]
      }
    }
  }

  backups = {
    schedule = { enabled = true, frequency = "6h", keep_daily = 7 }
  }
}
```

- **Mistakes show up in the plan.** The beacon checks the configuration before anything changes.
- **No surprise restarts.** The plan warns you when an apply restarts the server. Beacon takes a backup first, and the apply waits until the server is back.
- **Drift is found and fixed.** If someone changes a setting outside your code, the next plan shows it.
- **Works with any host.** The provider only talks to your beacon, wherever it runs.

## Get started

- [Provider setup](docs/index.md)
- [Bring an existing beacon under OpenTofu](docs/guides/existing-beacon.md), with the configuration written for you
- [`beacon_config` reference](docs/resources/config.md)

You need a beacon on 0.87.0 or newer. Not running one yet? [Deploy a beacon](https://beacon-mc.io/docs).

If you don't use OpenTofu, a [`beacon.yaml`](https://beacon-mc.io/docs/manage/config-as-code) and the `beacon` CLI manage the same settings without a state file.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). For security issues, see [SECURITY.md](SECURITY.md).

Licensed under [Apache-2.0](LICENSE).
