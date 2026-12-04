resource "twelvehappy_status_page" "public" {
  slug  = "acme"
  title = "Acme status"

  components = [
    {
      monitor_id    = twelvehappy_monitor.site.id
      display_name  = "Website"
      display_order = 1
    },
    {
      monitor_id    = twelvehappy_monitor.api.id
      display_name  = "API"
      display_order = 2
    },
  ]
}
