# A new alert channel alerts nothing until it is routed here.
resource "twelvehappy_monitor_routing" "site" {
  monitor_id = twelvehappy_monitor.site.id

  route {
    alert_channel_id = twelvehappy_alert_channel.ops.id
  }

  # Escalation: if still down after 15 minutes, tell the on-call phone too.
  # A delay above 0 is on Pro and Agency.
  route {
    alert_channel_id = twelvehappy_alert_channel.oncall.id
    delay_seconds    = 900
    on_severity      = "down"
  }
}
