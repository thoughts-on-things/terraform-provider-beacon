# Contributing

Bug reports and pull requests are welcome. For anything larger than a small fix, open an issue first.

You need [Go](https://go.dev), [OpenTofu](https://opentofu.org) and [`just`](https://just.systems).

```sh
just test   # unit tests, and the provider against a stand-in beacon
just lint
just docs   # regenerate docs/ from the schema, templates/ and examples/
just e2e    # the provider against a real beacon and Minecraft server (needs Docker)
```

## How it fits together

The beacon does the work. It validates, diffs and applies configuration itself, and the provider asks it over the [config API](https://beacon-mc.io/docs/manage/config-as-code).

| Path | What it does |
| --- | --- |
| `internal/api` | Client for the config API |
| `internal/document` | Reads `beacon.v1.json`, the schema of `beacon.yaml`, and derives the attributes and value conversions from it |
| `internal/provider` | The provider, the `beacon_config` resource and the data source |
| `e2e` | A real beacon, from create to destroy |

To pick up a setting that Beacon added, run `just update-schema v0.89.0` with the release that has it. The tests name every setting that still needs a line in `internal/document/descriptions.go`. Then run `just docs`.

To try a local build in your own configuration, run `go install .` and add this to `~/.tofurc`:

```hcl
provider_installation {
  dev_overrides { "thoughts-on-things/beacon" = "/home/you/go/bin" }
  direct {}
}
```

## Pull requests

Pull requests are squash-merged and the title becomes the commit message, so it must be a [Conventional Commit](https://www.conventionalcommits.org) such as `feat: add a setting` or `fix: keep the token out of errors`. `CHANGELOG.md` is written from those titles. [RELEASING.md](RELEASING.md) covers releases.
