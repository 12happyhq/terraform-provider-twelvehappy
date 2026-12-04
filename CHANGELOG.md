# Changelog

## 0.1.0 (unreleased)

First release. Five resources and two data sources:

- `twelvehappy_monitor`, `twelvehappy_alert_channel`, `twelvehappy_monitor_routing`, `twelvehappy_maintenance_window`, `twelvehappy_status_page`
- data sources `twelvehappy_organization` and `twelvehappy_monitor`
- `organization_id` on the provider and on each resource, for an Agency key managing a client workspace
- an `interval_seconds` below the plan's floor is raised to it, with a warning at plan time
- secrets (alert channel destinations, webhook secrets, request headers and bodies, a status page password, a heartbeat address) are Sensitive and held in state
