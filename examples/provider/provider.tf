terraform {
  required_providers {
    twelvehappy = {
      source = "12happyhq/twelvehappy"
    }
  }
}

# The key is read from the TWELVEHAPPY_API_KEY environment variable.
provider "twelvehappy" {}
