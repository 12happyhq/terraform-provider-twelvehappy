data "twelvehappy_organization" "current" {}

output "plan" {
  value = data.twelvehappy_organization.current.plan
}
