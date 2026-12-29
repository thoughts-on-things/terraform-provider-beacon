data "beacon_config" "live" {}

output "minecraft_versions" {
  value = { for name, loadout in data.beacon_config.live.loadouts.items : name => loadout.env["VERSION"] }
}
