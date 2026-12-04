resource "twelvehappy_maintenance_window" "release" {
  title     = "Release 4.2"
  starts_at = "2026-12-05T22:00:00Z"
  ends_at   = "2026-12-05T23:00:00Z"
  suppress  = "alerts" # keep checking, silence the alerts

  # Left out, the window applies to every monitor in the organization.
  monitors = [twelvehappy_monitor.site.id]
}
