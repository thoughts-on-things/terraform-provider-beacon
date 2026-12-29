package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

const address = "beacon_config.test"

func providers() map[string]func() (tfprotov6.ProviderServer, error) {
	return map[string]func() (tfprotov6.ProviderServer, error){
		"beacon": providerserver.NewProtocol6WithError(New("test")()),
	}
}

// config is a provider block for the fake beacon, then body.
func (b *fakeBeacon) config(token, body string) string {
	return fmt.Sprintf("provider \"beacon\" {\n  url   = %q\n  token = %q\n}\n", b.url, token) + body
}

func run(t *testing.T, steps ...resource.TestStep) {
	t.Helper()
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: providers(), Steps: steps})
}

// check asserts something about the beacon itself.
func check(ok func() bool, message string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if !ok() {
			return fmt.Errorf("%s", message)
		}
		return nil
	}
}

func value(path tfjsonpath.Path, want knownvalue.Check) statecheck.StateCheck {
	return statecheck.ExpectKnownValue(address, path, want)
}

func names(want ...string) knownvalue.Check {
	checks := make([]knownvalue.Check, len(want))
	for i, name := range want {
		checks[i] = knownvalue.StringExact(name)
	}
	return knownvalue.SetExact(checks)
}

const settings = `
resource "beacon_config" "test" {
  backups = {
    schedule = { enabled = true, frequency = "6h" }
  }
  map = {
    nether_ceiling = "none"
  }
}
`

func TestSettings(t *testing.T) {
	t.Setenv("GITHUB_REPOSITORY", "acme/servers")
	t.Setenv("GITHUB_SERVER_URL", "")
	b := newFakeBeacon(t)
	schedule := func() map[string]any { return b.spec["backups"].(map[string]any)["schedule"].(map[string]any) }

	run(t,
		resource.TestStep{
			Config: b.config(adminToken, settings),
			ConfigStateChecks: []statecheck.StateCheck{
				value(tfjsonpath.New("manage"), names("backups", "map")),
				value(tfjsonpath.New("in_sync"), knownvalue.Bool(true)),
				value(tfjsonpath.New("chat"), knownvalue.Null()),
			},
			Check: resource.ComposeTestCheckFunc(
				check(func() bool { return schedule()["frequency"] == "6h" }, "the schedule wasn't applied"),
				check(func() bool { return schedule()["keepDaily"] == 0.0 }, "a setting that wasn't configured changed"),
				check(func() bool { return b.spec["map"].(map[string]any)["netherCeiling"] == nil }, `"none" wasn't sent as null`),
				check(func() bool { return b.source == "https://github.com/acme/servers" }, "the source isn't the repository"),
				check(func() bool { return b.restarts == 0 }, "settings restarted the server"),
			),
		},
		// Someone changes a configured setting, and one that isn't.
		resource.TestStep{
			PreConfig: b.edit(func(map[string]any) {
				schedule()["frequency"] = "weekly"
				schedule()["keepDaily"] = 3.0
			}),
			Config: b.config(adminToken, settings),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
			}},
			Check: resource.ComposeTestCheckFunc(
				check(func() bool { return schedule()["frequency"] == "6h" }, "the drift wasn't fixed"),
				check(func() bool { return schedule()["keepDaily"] == 3.0 }, "a setting that wasn't configured changed"),
			),
		},
		// Dropping a section unlocks it and keeps its settings.
		resource.TestStep{
			Config: b.config(adminToken, `
				resource "beacon_config" "test" {
				  map = { nether_ceiling = 100 }
				}
			`),
			Check: resource.ComposeTestCheckFunc(
				check(func() bool { return fmt.Sprint(b.manage) == "[map]" }, "backups is still locked"),
				check(func() bool { return schedule()["frequency"] == "6h" }, "dropping the section changed it"),
			),
		},
		resource.TestStep{
			Config: b.config(adminToken, `
				resource "beacon_config" "test" {
				  map    = { nether_ceiling = 100 }
				  manage = []
				}
			`),
			Check: check(func() bool { return len(b.manage) == 0 }, "map is still locked"),
		},
	)
}

func TestDestroyUnlocksAndKeepsSettings(t *testing.T) {
	b := newFakeBeacon(t)
	run(t,
		resource.TestStep{Config: b.config(adminToken, settings)},
		resource.TestStep{Config: b.config(adminToken, settings), Destroy: true},
	)
	if len(b.manage) != 0 {
		t.Errorf("still locked: %v", b.manage)
	}
	if got := b.spec["map"].(map[string]any)["netherCeiling"]; got != nil {
		t.Errorf("destroy changed netherCeiling to %v", got)
	}
}

const loadouts = `
resource "beacon_config" "test" {
  loadouts = {
    active = "survival"
    items = {
      survival = {
        world_name = "world"
        env        = { TYPE = "FABRIC", VERSION = "26.3", MOTD = %q }
        mods       = ["modrinth:lithium"]
      }
    }
  }
}
`

func TestLoadouts(t *testing.T) {
	b := newFakeBeacon(t)
	item := func() map[string]any {
		return b.spec["loadouts"].(map[string]any)["items"].([]any)[0].(map[string]any)
	}
	run(t,
		resource.TestStep{
			// The beacon stores the mod as "lithium". That isn't drift: the
			// test framework fails this step if the next plan has changes.
			Config: b.config(adminToken, fmt.Sprintf(loadouts, "one")),
			Check:  check(func() bool { return b.restarts == 1 }, "the server didn't restart once"),
		},
		resource.TestStep{
			PreConfig: b.edit(func(map[string]any) { item()["env"].(map[string]any)["PVP"] = "false" }),
			Config:    b.config(adminToken, fmt.Sprintf(loadouts, "one")),
			Check:     check(func() bool { return item()["env"].(map[string]any)["PVP"] == nil }, "the extra setting is still there"),
		},
		// The server runs something else than the saved loadout. No setting
		// shows that, only in_sync.
		resource.TestStep{
			PreConfig: b.edit(func(map[string]any) { b.pending = true }),
			Config:    b.config(adminToken, fmt.Sprintf(loadouts, "one")),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
			}},
			Check: check(func() bool { return !b.pending }, "the server wasn't restarted"),
		},
		// The active loadout is deleted, so the beacon refuses to plan state.
		resource.TestStep{
			PreConfig: b.edit(func(spec map[string]any) { spec["loadouts"] = map[string]any{"items": []any{}} }),
			Config:    b.config(adminToken, fmt.Sprintf(loadouts, "one")),
			Check:     check(func() bool { return item()["name"] == "survival" }, "the loadout wasn't created again"),
		},
	)
}

func TestFailedRestart(t *testing.T) {
	b := newFakeBeacon(t)
	b.brokenMOTD = "broken"
	failure := regexp.MustCompile(`(?s)server didn't restart.*never\s+answered`)
	run(t,
		// Create leaves no state behind, so the retry isn't a replacement.
		resource.TestStep{Config: b.config(adminToken, fmt.Sprintf(loadouts, "broken")), ExpectError: failure},
		resource.TestStep{
			Config: b.config(adminToken, fmt.Sprintf(loadouts, "works")),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(address, plancheck.ResourceActionCreate),
			}},
		},
		// Update keeps what the beacon saved and tries the restart again.
		resource.TestStep{Config: b.config(adminToken, fmt.Sprintf(loadouts, "broken")), ExpectError: failure},
		resource.TestStep{
			PreConfig: b.edit(func(map[string]any) { b.brokenMOTD = "" }),
			Config:    b.config(adminToken, fmt.Sprintf(loadouts, "broken")),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectKnownValue(address, tfjsonpath.New("in_sync"), knownvalue.Bool(true)),
			}},
			Check: check(func() bool { return !b.pending }, "the restart wasn't retried"),
		},
	)
}

func TestImport(t *testing.T) {
	b := newFakeBeacon(t)
	run(t,
		resource.TestStep{Config: b.config(adminToken, settings)},
		resource.TestStep{
			Config:        b.config(readToken, settings),
			ResourceName:  address,
			ImportState:   true,
			ImportStateId: "backups, map",
			ImportStateCheck: func(states []*terraform.InstanceState) error {
				got := states[0].Attributes
				for key, want := range map[string]string{
					"backups.schedule.frequency": "6h", "backups.capture.skip_regenerable_caches": "true",
					"map.nether_ceiling": "none", "in_sync": "true", "manage.#": "2",
				} {
					if got[key] != want {
						return fmt.Errorf("%s = %q, want %q", key, got[key], want)
					}
				}
				if _, set := got["chat.%"]; set {
					return fmt.Errorf("chat was imported without being asked for")
				}
				return nil
			},
		},
		resource.TestStep{
			Config: b.config(readToken, settings), ResourceName: address, ImportState: true, ImportStateId: "players",
			ExpectError: regexp.MustCompile("Invalid import id"),
		},
	)
}

func TestDataSource(t *testing.T) {
	b := newFakeBeacon(t)
	run(t, resource.TestStep{
		Config: b.config(readToken, `data "beacon_config" "live" {}`),
		ConfigStateChecks: []statecheck.StateCheck{
			statecheck.ExpectKnownValue("data.beacon_config.live",
				tfjsonpath.New("map").AtMapKey("nether_ceiling"), knownvalue.StringExact("104")),
		},
	})
}

func TestRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		token, body string
		locked      []string
		want        string
	}{
		"bad token":        {"bcn_nope", settings, nil, "Missing or invalid API token"},
		"read-only token":  {readToken, settings, nil, "read-only"},
		"invalid document": {adminToken, `resource "beacon_config" "test" { loadouts = { active = "nope" } }`, nil, "no loadout named"},
		"unknown choice":   {adminToken, `resource "beacon_config" "test" { map = { map_mode = "sideways" } }`, nil, "Invalid Attribute Value"},
		"out of range":     {adminToken, `resource "beacon_config" "test" { map = { nether_ceiling = 300 } }`, nil, "whole number from 0"},
		"lock held by something else": {
			adminToken, `resource "beacon_config" "test" { map = { map_mode = "live" } }`, []string{"chat"}, "locked these",
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newFakeBeacon(t)
			if tc.locked != nil {
				b.manage = tc.locked
			}
			run(t, resource.TestStep{Config: b.config(tc.token, tc.body), ExpectError: regexp.MustCompile(tc.want)})
		})
	}
}

// A url that comes from another resource is unknown until that one is applied.
func TestUnknownProviderURL(t *testing.T) {
	b := newFakeBeacon(t)
	run(t, resource.TestStep{
		Config: fmt.Sprintf(`
			resource "terraform_data" "host" { input = %q }
			provider "beacon" {
			  url   = terraform_data.host.output
			  token = %q
			}
		`, b.url, adminToken) + settings,
		Check: check(func() bool { return len(b.manage) == 2 }, "the configuration wasn't applied"),
	})
}

// Values that aren't known yet skip the preview and are applied all the same.
func TestUnknownValue(t *testing.T) {
	b := newFakeBeacon(t)
	run(t, resource.TestStep{
		Config: b.config(adminToken, `
			resource "terraform_data" "message" { input = "welcome" }
			resource "beacon_config" "test" {
			  chat = { announcer = { message = terraform_data.message.output } }
			}
		`),
		Check: check(func() bool {
			return b.spec["chat"].(map[string]any)["announcer"].(map[string]any)["message"] == "welcome"
		}, "the message wasn't applied"),
	})
}
