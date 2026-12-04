// gendocs writes docs/ from the provider's schemas and examples/. Run it from the repository root.
package main

import (
	"fmt"
	"os"

	"github.com/12happyhq/terraform-provider-twelvehappy/internal/docs"
)

func main() {
	if err := docs.Write("."); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
