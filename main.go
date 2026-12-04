// terraform-provider-twelvehappy manages 12happy monitors, alert channels,
// routing, maintenance windows and status pages as code.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/12happyhq/terraform-provider-twelvehappy/internal/provider"
)

// version is set by GoReleaser.
var version = "dev"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "set to true to run the provider with support for debuggers")
	flag.Parse()

	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/12happyhq/twelvehappy",
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}
