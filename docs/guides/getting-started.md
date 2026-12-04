---
page_title: "Getting started: a monitor and a status page"
subcategory: ""
description: |-
  A monitor, an email alert and a status page in about 20 lines, and what destroying them removes.
---

# Getting started

This sets up a monitor, an email alert for it and a public status page, then removes them again.

## 1. Create an API key

In the 12happy console, open **API keys** and create a key that can change monitors and alert channels (the `monitors:read`, `monitors:write`, `channels:read` and `channels:write` scopes; add `organizations:read` to use the `twelvehappy_organization` data source). The key acts with the role of the person who made it, so an owner, admin or editor has to create it.

The Free plan has one API key, and it is shared with the 12happy MCP server. A second key for Terraform is on the Pro plan.

Give the key to Terraform in the environment, so it stays out of your files:

```shell
export TWELVEHAPPY_API_KEY="mon_live_..."
```

## 2. Write the configuration

```terraform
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
```

Run `terraform init` and `terraform apply`. The status page is at the `public_url` it reports.

**A new alert channel alerts nothing until it is routed.** That is what `twelvehappy_monitor_routing` is for: it connects channels to one monitor, and owns all of that monitor's routes.

## What the plan limits

Your plan limits what can be created: how many monitors and status pages, the shortest check interval, the check locations, and whether a feature such as maintenance windows, PagerDuty or escalation is available. When a limit is hit, the error shows the API's own sentence, such as `Your Free plan does not include maintenance windows.`

An `interval_seconds` below your plan's shortest (Free 300, Pro 30, Agency 15) is raised to it. The plan shows the raised value, with a warning, so there is no surprise after apply.

## Agency: client workspaces

An Agency key can manage a client's workspace. Set `organization_id` to the workspace's id in the provider block, or on single resources. Changing a resource's `organization_id` recreates it. Use the `twelvehappy_organization` data source to see which plan an organization is on.

## Secrets and the state file

Alert channel destinations (a Slack webhook URL is a credential), webhook secrets, monitor request headers and bodies, a status page password and a heartbeat monitor's address are marked sensitive: Terraform does not print them. They are still stored in the state file in clear text, so keep the state in an encrypted backend that only the right people can read.

A secret changed outside Terraform is not noticed, because the API never returns it, except where the page below says otherwise. After an import, a secret is unknown to Terraform, so the first apply sends it again with the same value, which does no harm.

## What destroy removes

`terraform destroy` removes what the configuration created:

- A **monitor** is deleted with its history: its results, incidents and uptime figures go with it.
- An **alert channel**, a **maintenance window** and a **status page** are deleted.
- A **monitor routing** is emptied: the monitor stays and alerts nobody.

Nothing named in your configuration is left behind.
