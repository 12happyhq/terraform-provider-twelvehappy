resource "twelvehappy_monitor" "site" {
  name       = "Marketing site"
  check_type = "http"
  target     = "https://example.com/"

  # Below the plan's floor (Free 300, Pro 30, Agency 15) this is raised to it, with a warning.
  interval_seconds = 60
}

resource "twelvehappy_monitor" "api" {
  name       = "API health"
  check_type = "keyword"
  target     = "https://api.example.com/health"

  keyword_match         = "ok"
  expected_status_codes = [200]

  # Sensitive: kept in Terraform's state in clear text.
  request_headers = {
    Authorization = "Bearer ${var.health_token}"
  }
}

variable "health_token" {
  type      = string
  sensitive = true
}
