// Command terraform-provider-beacon manages a Beacon Minecraft server from
// OpenTofu or Terraform.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/thoughts-on-things/terraform-provider-beacon/internal/provider"
)

//go:generate go tool tfplugindocs generate --provider-name beacon --tf-version 1.17.3

// Set by GoReleaser.
var version = "dev"

func main() {
	debug := flag.Bool("debug", false, "run so a debugger like delve can attach")
	flag.Parse()

	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.opentofu.org/thoughts-on-things/beacon",
		Debug:   *debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}
