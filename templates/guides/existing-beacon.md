---
page_title: "Bring an existing beacon under OpenTofu"
description: |-
  Write the configuration from what your beacon already runs, and plan it from pull requests.
---

# Bring an existing beacon under OpenTofu

OpenTofu can write the configuration from what your beacon runs today. Nothing on the beacon changes until you apply.

## Import the beacon

1. In the dashboard, open **Config as code**, then **API tokens**, and create a **Plan and apply** token.

2. Create `main.tf`:

   ```terraform
   terraform {
     required_providers {
       beacon = {
         source = "thoughts-on-things/beacon"
       }
     }
   }

   provider "beacon" {
     url = "https://mc.example.com"
   }

   import {
     to = beacon_config.this
     id = "all" # or some sections, such as "backups,map"
   }
   ```

3. Let OpenTofu write the resource:

   ```sh
   export BEACON_API_TOKEN=bcn_...
   tofu plan -generate-config-out=beacon.tf
   ```

   OpenTofu can't write a loadout whose name has spaces or dots: the command fails with `Missing key/value separator` and writes no file. Rename the loadout in the dashboard first, or use Terraform 1.5 or newer for this one step:

   ```sh
   terraform init
   terraform plan -generate-config-out=beacon.tf
   ```

   Then delete `.terraform` and `.terraform.lock.hcl`, run `tofu init`, and carry on with OpenTofu.

4. Read `beacon.tf` and delete what you don't want to manage. The beacon keeps its own value for a setting you delete, so the plan shows it going to `null` and nothing changes on the server.

5. `manage` lists the sections that are locked in the dashboard, and an import copies the current list. Delete the line to lock every section in the file.

6. Run `tofu apply`, then delete the `import` block.

## Move from beacon.yaml

Follow the same steps. The settings have the same names in `snake_case`, so `hourUtc` becomes `hour_utc`, and loadouts are a map with the name as the key. For `${env:NAME}` references, use variables.

Once `tofu plan` shows no changes, delete `beacon.yaml` and the workflow that applies it. Two owners would keep undoing each other.

## Plan from pull requests

Give pull requests a **Read-only** token, so that only the job on `main` can change the server:

```yaml
name: beacon
on:
  pull_request:
  push:
    branches: [main]

permissions:
  contents: read

concurrency:
  group: beacon
  cancel-in-progress: false

jobs:
  plan:
    if: github.event_name == 'pull_request'
    runs-on: ubuntu-latest
    env:
      BEACON_API_TOKEN: ${{ secrets.BEACON_PLAN_TOKEN }}
    steps:
      - uses: actions/checkout@v7
      - uses: opentofu/setup-opentofu@v2
      - run: tofu init
      - run: tofu plan -lock=false

  apply:
    if: github.event_name == 'push'
    runs-on: ubuntu-latest
    environment: production
    env:
      BEACON_API_TOKEN: ${{ secrets.BEACON_API_TOKEN }}
    steps:
      - uses: actions/checkout@v7
      - uses: opentofu/setup-opentofu@v2
      - run: tofu init
      - run: tofu apply -auto-approve
```

This needs a [backend](https://opentofu.org/docs/language/settings/backends/configuration/) that keeps the state between runs, such as an S3 bucket.
