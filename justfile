# List the recipes.
default:
    @just --list

# Unit tests, and the provider against a stand-in beacon.
test:
    TF_ACC_TERRAFORM_PATH="${TF_ACC_TERRAFORM_PATH:-$(command -v tofu)}" TF_ACC_PROVIDER_HOST=registry.opentofu.org go test -race ./...

lint:
    golangci-lint run
    tofu fmt -check -recursive examples e2e

# Regenerate docs/ from the schema, templates/ and examples/.
docs:
    go generate ./...

# The provider against a real beacon and Minecraft server.
e2e *image:
    e2e/run.sh {{ image }}

# Take beacon.yaml's schema from a Beacon release, such as v0.89.0.
update-schema tag:
    curl -fsSL https://raw.githubusercontent.com/thoughts-on-things/beacon-mc/{{ tag }}/schemas/beacon.v1.json -o internal/document/beacon.v1.json
    go test ./internal/document
