# Terraform provider for 12happy

<a href="https://www.producthunt.com/posts/12happy?utm_source=badge-featured&utm_medium=badge&ref=github-readme" target="_blank"><img src="https://api.producthunt.com/widgets/embed-image/v1/featured.svg?post_id=1359880&theme=light" alt="12happy - Featured on Product Hunt" width="250" height="54" /></a>

Manage [12happy](https://12hpy.com) monitors, alert channels, alert routing, maintenance windows and status pages with Terraform or OpenTofu.

```terraform
terraform {
  required_providers {
    twelvehappy = { source = "12happyhq/twelvehappy" }
  }
}

provider "twelvehappy" {} # the API key is read from TWELVEHAPPY_API_KEY

resource "twelvehappy_monitor" "site" {
  name       = "Example"
  check_type = "http"
  target     = "https://example.com/"
}
```

- Resources: `twelvehappy_monitor`, `twelvehappy_alert_channel`, `twelvehappy_monitor_routing`, `twelvehappy_maintenance_window`, `twelvehappy_status_page`.
- Visual monitors (Pro and Agency): `check_type = "visual"` creates a [visual monitor](https://www.12hpy.com/visual-monitoring). It takes screenshots of a page on a schedule, compares them with a reference screenshot, and alerts you when the page is blank or changed more than the limit you set with `visual_sensitivity` (`low`, `medium` or `high`). The screenshots and results are in the console, not in Terraform.
- Data sources: `twelvehappy_organization`, `twelvehappy_monitor`.
- Documentation: [docs/](docs/), starting with the [getting started guide](docs/guides/getting-started.md).
- Needs an API key: the Free plan has one (shared with the 12happy MCP server), a second is on Pro.

Not managed: API keys, members, billing, imports, client reports, incidents, status page updates and subscribers.

**Secrets are kept in Terraform's state**, in clear text, though marked sensitive. Use an encrypted state backend. Destroying a monitor deletes its history.

## Development

```shell
make test      # unit tests: the client, every resource against a fake API, the docs and examples
make vet
make lint      # needs golangci-lint
make docs      # regenerate docs/ from the schemas and examples/
```

The unit tests need no Terraform binary and no key. The acceptance tests run the provider with a real
Terraform against a real, dedicated Pro test organization:

```shell
export TWELVEHAPPY_API_KEY=...        # a key of the test organization
export TWELVEHAPPY_TEST_ORG=...       # that organization's id
make testacc
make sweep                            # deletes anything left named tf-acc-*
```

Releases are made by pushing a tag (`v0.1.0`): the `release` workflow runs GoReleaser and signs the checksums with the repository's GPG key, held in the secrets `GPG_PRIVATE_KEY`, `GPG_PASSPHRASE` and `GPG_FINGERPRINT`.

## Licence

MIT. See [LICENSE](LICENSE).
