package document

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

func section(t *testing.T, name string) *Field {
	t.Helper()
	for _, s := range Sections {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no section %q", name)
	return nil
}

func decode(t *testing.T, text string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// assertJSON compares a converted value with JSON text.
func assertJSON(t *testing.T, got any, want string) {
	t.Helper()
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decode(t, string(encoded)), decode(t, want)) {
		t.Errorf("got  %s\nwant %s", encoded, want)
	}
}

func fromJSON(t *testing.T, f *Field, text string) attr.Value {
	t.Helper()
	v, err := f.FromJSON(decode(t, text))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestEverySettingIsDescribed(t *testing.T) {
	used := map[string]bool{}
	var walk func(path string, f *Field)
	walk = func(path string, f *Field) {
		used[path] = true
		if f.Description == "" {
			t.Errorf("%s has no description: add one to descriptions.go", path)
		}
		if f.elem != nil {
			f = f.elem
		}
		for _, child := range f.fields {
			walk(join(path, child.JSON), child)
		}
	}
	for _, s := range Sections {
		walk(s.JSON, s)
	}
	for path := range descriptions {
		if !used[path] {
			t.Errorf("descriptions.go describes %s, which beacon.v1.json doesn't have", path)
		}
	}
}

func TestSnakeCase(t *testing.T) {
	for in, want := range map[string]string{
		"hourUtc": "hour_utc", "vantageMemoryMiB": "vantage_memory_mib", "sha512": "sha512", "vantageCaveY": "vantage_cave_y",
	} {
		if got := snakeCase(in); got != want {
			t.Errorf("snakeCase(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRoundTrip(t *testing.T) {
	for name, text := range map[string]string{
		"loadouts": `{
			"active": "survival",
			"items": [
				{"name": "creative", "description": null, "worldName": "flat", "env": {}, "mods": []},
				{
					"name": "survival", "description": "Main", "worldName": "world",
					"env": {"TYPE": "FABRIC", "VERSION": "26.3"}, "mods": ["lithium"],
					"modConfig": [{"slug": "voicechat", "path": "a.properties", "format": "properties", "values": {"port": "1"}}],
					"clientLoader": "", "shared": true
				}
			]
		}`,
		"backups": `{"schedule": {"enabled": true, "keepDaily": 7}, "announce": {}}`,
		"map":     `{"netherCeiling": 104, "ambientLight": 0.25, "vantageMemoryMiB": 512}`,
		"chat":    `{"announcer": {"message": "hi"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := section(t, name)
			assertJSON(t, f.ToJSON(fromJSON(t, f, text)), text)
		})
	}
}

func TestNoneIsNull(t *testing.T) {
	f := section(t, "map")
	value := fromJSON(t, f, `{"netherCeiling": null}`)
	if got := value.(basetypes.ObjectValue).Attributes()["nether_ceiling"].String(); got != `"none"` {
		t.Errorf("nether_ceiling = %s", got)
	}
	// The one that was never set stays out of the document.
	assertJSON(t, f.ToJSON(value), `{"netherCeiling": null}`)
}

func TestFromJSONIgnoresUnknownKeysAndRejectsWrongTypes(t *testing.T) {
	f := section(t, "chat")
	assertJSON(t, f.ToJSON(fromJSON(t, f, `{"announcer": {"enabled": true, "fromTheFuture": 1}}`)), `{"announcer": {"enabled": true}}`)
	if _, err := f.FromJSON(decode(t, `{"announcer": {"enabled": "yes"}}`)); err == nil {
		t.Error("a string was accepted for a boolean")
	}
}

func TestRefresh(t *testing.T) {
	const state = `{"active": "a", "items": [
		{"name": "a", "description": null, "worldName": "world", "env": {"MOTD": "hi"}, "mods": ["modrinth:lithium"]},
		{"name": "a.b", "description": null, "worldName": "other", "env": {"MOTD": "yo"}, "mods": []}
	]}`
	const live = `{"active": "a", "items": [
		{"name": "a", "description": "new", "worldName": "world", "env": {"MOTD": "changed", "PVP": "false"}, "mods": ["lithium"], "shared": true},
		{"name": "a.b", "description": null, "worldName": "other", "env": {"MOTD": "yo"}, "mods": []},
		{"name": "elsewhere", "description": null, "worldName": "x", "env": {}, "mods": []}
	]}`
	for name, tc := range map[string]struct {
		live    string
		changed []string
		want    string
	}{
		"nothing changed keeps the way things were written": {live, nil, state},
		"only what changed is updated": {live, []string{"items.a.env.MOTD", "items.a.env.PVP"}, `{"active": "a", "items": [
			{"name": "a", "description": null, "worldName": "world", "env": {"MOTD": "changed", "PVP": "false"}, "mods": ["modrinth:lithium"]},
			{"name": "a.b", "description": null, "worldName": "other", "env": {"MOTD": "yo"}, "mods": []}
		]}`},
		"a deleted loadout is dropped": {`{"active": null, "items": [
			{"name": "a.b", "description": null, "worldName": "other", "env": {"MOTD": "yo"}, "mods": []}
		]}`, []string{"active", "items.a"}, `{"items": [
			{"name": "a.b", "description": null, "worldName": "other", "env": {"MOTD": "yo"}, "mods": []}
		]}`},
	} {
		t.Run(name, func(t *testing.T) {
			f := section(t, "loadouts")
			got, err := f.Refresh(fromJSON(t, f, state), decode(t, tc.live), tc.changed)
			if err != nil {
				t.Fatal(err)
			}
			assertJSON(t, f.ToJSON(got), tc.want)
		})
	}
}
