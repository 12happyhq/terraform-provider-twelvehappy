resource "twelvehappy_alert_channel" "ops" {
  name         = "Ops mailbox"
  channel_type = "email"
  destination  = "ops@example.com"
}

resource "twelvehappy_alert_channel" "slack" {
  name         = "Slack #alerts"
  channel_type = "slack"
  destination  = var.slack_webhook_url # Sensitive
}

resource "twelvehappy_alert_channel" "hook" {
  name           = "Incident tool"
  channel_type   = "webhook"
  destination    = "https://hooks.example.com/12happy"
  webhook_secret = var.hook_secret # Sensitive, 16 characters or more
}

# Created, but unverified until the number answers a code in the console.
resource "twelvehappy_alert_channel" "oncall" {
  name         = "On-call phone"
  channel_type = "sms"
  destination  = "+972501234567"
  sms_consent  = true
}

variable "slack_webhook_url" {
  type      = string
  sensitive = true
}

variable "hook_secret" {
  type      = string
  sensitive = true
}
