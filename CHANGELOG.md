# Changelog

## 0.1.2

- When `target` changes, the configured `request_body` is sent again with it (`null` when there is none): the API asks for the body again whenever a monitor's address moves to another host, as it does for the headers. If the monitor already has a request body, configure it here before changing `target`: otherwise it is removed.

## 0.1.1

- `request_headers`: the API no longer returns the values of a monitor's request headers, only the names, each value as `********`. The provider reads a masked value as the configured value of the same name, so a plan right after apply shows no diff. A value changed outside Terraform is no longer noticed; a header added or removed there still is.
- When `target` changes, the configured `request_headers` are sent again with it: the API asks for the values again whenever a monitor's address moves to another host.

## 0.1.0 (5 December 2026)

First release. Five resources and two data sources:

- `twelvehappy_monitor`, `twelvehappy_alert_channel`, `twelvehappy_monitor_routing`, `twelvehappy_maintenance_window`, `twelvehappy_status_page`
- data sources `twelvehappy_organization` and `twelvehappy_monitor`
- `organization_id` on the provider and on each resource, for an Agency key managing a client workspace
- an `interval_seconds` below the plan's floor is raised to it, with a warning at plan time
- secrets (alert channel destinations, webhook secrets, request headers and bodies, a status page password, a heartbeat address) are Sensitive and held in state
