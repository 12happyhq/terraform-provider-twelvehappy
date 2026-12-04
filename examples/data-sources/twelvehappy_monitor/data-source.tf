data "twelvehappy_monitor" "existing" {
  name = "Marketing site"
}

resource "twelvehappy_status_page" "from_existing" {
  slug  = "acme-existing"
  title = "Acme"

  components = [{
    monitor_id = data.twelvehappy_monitor.existing.id
  }]
}
