# A monitor, an email alert and a status page: about 20 lines.
terraform {
  required_providers {
    twelvehappy = { source = "12happyhq/twelvehappy" }
  }
}

provider "twelvehappy" {} # the key is in TWELVEHAPPY_API_KEY

resource "twelvehappy_monitor" "site" {
  name       = "Example"
  check_type = "http"
  target     = "https://example.com/"
}

resource "twelvehappy_alert_channel" "me" {
  name         = "Me"
  channel_type = "email"
  destination  = "me@example.com"
}

resource "twelvehappy_monitor_routing" "site" {
  monitor_id = twelvehappy_monitor.site.id
  route { alert_channel_id = twelvehappy_alert_channel.me.id }
}

resource "twelvehappy_status_page" "page" {
  slug       = "example-status"
  title      = "Example status"
  components = [{ monitor_id = twelvehappy_monitor.site.id }]
}
