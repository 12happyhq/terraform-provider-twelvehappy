package provider

// Acceptance tests: they run the provider with a real Terraform binary against a
// real 12happy test organization, so they are skipped unless TF_ACC=1.
//
//   TF_ACC=1 TWELVEHAPPY_API_KEY=... TWELVEHAPPY_TEST_ORG=... go test ./internal/provider -run TestAcc -v -timeout 30m
//
// TWELVEHAPPY_API_KEY is a key of a DEDICATED Pro test organization (monitors:read and
// write, channels:read and write, organizations:read); TWELVEHAPPY_TEST_ORG is that
// organization's id (left out: the key's own). Everything the tests create is named
// "tf-acc-..." and each test checks that destroy leaves nothing of the sort behind.
// `go test ./internal/provider -sweep=12happy` deletes any leftovers.

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/12happyhq/terraform-provider-twelvehappy/internal/client"
)

const accPrefix = "tf-acc-"

var protoV6Factories = map[string]func() (tfprotov6.ProviderServer, error){
	"twelvehappy": providerserver.NewProtocol6WithError(New("test")()),
}

func TestMain(m *testing.M) { resource.TestMain(m) }

func accPreCheck(t *testing.T) {
	t.Helper()
	if os.Getenv("TWELVEHAPPY_API_KEY") == "" {
		t.Fatal("TWELVEHAPPY_API_KEY must be set for acceptance tests (a key of the dedicated test organization)")
	}
}

func accOrg() string {
	if o := os.Getenv("TWELVEHAPPY_TEST_ORG"); o != "" {
		return o
	}
	return "me"
}

func accClient(t *testing.T) *client.Client {
	t.Helper()
	c, err := client.New(client.Config{APIKey: os.Getenv("TWELVEHAPPY_API_KEY"), BaseURL: os.Getenv("TWELVEHAPPY_API_URL"), MaxRetries: 5})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func accProvider() string {
	return fmt.Sprintf("provider \"twelvehappy\" {\n  organization_id = %q\n}\n", accOrg())
}

// nothingNamedAccLeft is CheckDestroy: the organization has no monitor, channel, window or page named tf-acc-*.
func nothingNamedAccLeft(kind string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		c, err := client.New(client.Config{APIKey: os.Getenv("TWELVEHAPPY_API_KEY"), BaseURL: os.Getenv("TWELVEHAPPY_API_URL"), MaxRetries: 5})
		if err != nil {
			return err
		}
		var out struct {
			Data []map[string]any `json:"data"`
		}
		if err := c.Do(context.Background(), "GET", "/organizations/"+url.PathEscape(accOrg())+"/"+kind+"?per_page=100", nil, &out); err != nil {
			return err
		}
		for _, row := range out.Data {
			for _, key := range []string{"name", "title", "slug"} {
				if s, _ := row[key].(string); strings.HasPrefix(s, accPrefix) {
					return fmt.Errorf("%s %q is still there after destroy", kind, s)
				}
			}
		}
		return nil
	}
}

func TestAccMonitorAndStatusPage(t *testing.T) {
	cfg := func(name string) string {
		return accProvider() + fmt.Sprintf(`
resource "twelvehappy_monitor" "site" {
  name             = "%[1]s"
  check_type       = "http"
  target           = "https://example.com/"
  interval_seconds = 300
}

resource "twelvehappy_status_page" "page" {
  slug  = "tf-acc-%[2]s"
  title = "tf-acc status"
  components = [{
    monitor_id   = twelvehappy_monitor.site.id
    display_name = "Example"
  }]
}
`, name, strings.ToLower(strings.ReplaceAll(name, accPrefix, "")))
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { accPreCheck(t) },
		ProtoV6ProviderFactories: protoV6Factories,
		CheckDestroy:             resource.ComposeTestCheckFunc(nothingNamedAccLeft("monitors"), nothingNamedAccLeft("status-pages")),
		Steps: []resource.TestStep{
			{
				Config: cfg(accPrefix + "site"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet("twelvehappy_monitor.site", "id"),
					resource.TestCheckResourceAttr("twelvehappy_monitor.site", "interval_seconds", "300"),
					resource.TestCheckResourceAttrSet("twelvehappy_monitor.site", "home_region"),
					resource.TestCheckResourceAttrSet("twelvehappy_status_page.page", "public_url"),
					resource.TestCheckResourceAttr("twelvehappy_status_page.page", "components.#", "1"),
				),
			},
			{ResourceName: "twelvehappy_monitor.site", ImportState: true, ImportStateVerify: true},
			{ResourceName: "twelvehappy_status_page.page", ImportState: true, ImportStateVerify: true},
			{
				Config: cfg(accPrefix + "site-renamed"),
				Check:  resource.TestCheckResourceAttr("twelvehappy_monitor.site", "name", accPrefix+"site-renamed"),
			},
		},
	})
}

// The second plan of every step is empty (the framework checks it): defaults and
// computed values do not produce a permanent diff. This one adds the interval clamp.
func TestAccIntervalBelowThePlanFloorIsRaisedWithoutAPermanentDiff(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { accPreCheck(t) },
		ProtoV6ProviderFactories: protoV6Factories,
		CheckDestroy:             nothingNamedAccLeft("monitors"),
		Steps: []resource.TestStep{{
			Config: accProvider() + `
resource "twelvehappy_monitor" "fast" {
  name             = "tf-acc-fast"
  check_type       = "http"
  target           = "https://example.com/"
  interval_seconds = 10
}`,
			// Whatever the plan's floor is, what is planned is what the API holds.
			Check: resource.TestCheckResourceAttrWith("twelvehappy_monitor.fast", "interval_seconds", func(v string) error {
				if v == "" || v == "0" {
					return fmt.Errorf("interval_seconds = %q", v)
				}
				return nil
			}),
		}},
	})
}

func TestAccChannelAlertsNothingUntilRouted(t *testing.T) {
	cfg := func(routed bool) string {
		route := ""
		if routed {
			route = `
resource "twelvehappy_monitor_routing" "r" {
  monitor_id = twelvehappy_monitor.site.id
  route {
    alert_channel_id = twelvehappy_alert_channel.ops.id
  }
}`
		}
		return accProvider() + `
resource "twelvehappy_monitor" "site" {
  name       = "tf-acc-routed"
  check_type = "http"
  target     = "https://example.com/"
}

resource "twelvehappy_alert_channel" "ops" {
  name         = "tf-acc-ops"
  channel_type = "email"
  destination  = "tf-acc@example.com"
}
` + route
	}
	channelRoutedTo := func(want int) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			rs := s.RootModule().Resources["twelvehappy_alert_channel.ops"]
			var out struct {
				Data []any `json:"data"`
			}
			c, _ := client.New(client.Config{APIKey: os.Getenv("TWELVEHAPPY_API_KEY"), BaseURL: os.Getenv("TWELVEHAPPY_API_URL"), MaxRetries: 5})
			if err := c.Do(context.Background(), "GET", "/alert-channels/"+rs.Primary.ID+"/monitors", nil, &out); err != nil {
				return err
			}
			if len(out.Data) != want {
				return fmt.Errorf("the channel alerts %d monitors, want %d", len(out.Data), want)
			}
			return nil
		}
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { accPreCheck(t) },
		ProtoV6ProviderFactories: protoV6Factories,
		CheckDestroy:             resource.ComposeTestCheckFunc(nothingNamedAccLeft("monitors"), nothingNamedAccLeft("alert-channels")),
		Steps: []resource.TestStep{
			{Config: cfg(false), Check: channelRoutedTo(0)},
			{Config: cfg(true), Check: resource.ComposeTestCheckFunc(
				channelRoutedTo(1),
				resource.TestCheckResourceAttr("twelvehappy_monitor_routing.r", "route.#", "1"),
			)},
			{ResourceName: "twelvehappy_monitor_routing.r", ImportState: true, ImportStateVerify: true},
			{Config: cfg(false), Check: channelRoutedTo(0)}, // destroying the routing resource removes the route
		},
	})
}

func TestAccMaintenanceWindow(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { accPreCheck(t) },
		ProtoV6ProviderFactories: protoV6Factories,
		CheckDestroy:             nothingNamedAccLeft("maintenance-windows"),
		Steps: []resource.TestStep{
			{
				Config: accProvider() + `
resource "twelvehappy_maintenance_window" "w" {
  title     = "tf-acc-window"
  starts_at = "2030-01-01T00:00:00Z"
  ends_at   = "2030-01-01T01:00:00Z"
}`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("twelvehappy_maintenance_window.w", "suppress", "alerts"),
					resource.TestCheckNoResourceAttr("twelvehappy_maintenance_window.w", "monitors.#"),
				),
			},
			{ResourceName: "twelvehappy_maintenance_window.w", ImportState: true, ImportStateVerify: true},
		},
	})
}

func TestAccAnAPIRefusalIsAReadableDiagnostic(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { accPreCheck(t) },
		ProtoV6ProviderFactories: protoV6Factories,
		Steps: []resource.TestStep{{
			// "admin" is a reserved slug: the API's 422 field message is shown, not a stack trace.
			Config: accProvider() + `
resource "twelvehappy_status_page" "bad" {
  slug  = "admin"
  title = "tf-acc-refused"
}`,
			ExpectError: regexp.MustCompile(`(?s)Could not create the status page.*slug`),
		}},
	})
}

func init() {
	resource.AddTestSweepers("12happy", &resource.Sweeper{
		Name: "12happy",
		F: func(string) error {
			c, err := client.New(client.Config{APIKey: os.Getenv("TWELVEHAPPY_API_KEY"), BaseURL: os.Getenv("TWELVEHAPPY_API_URL"), MaxRetries: 5})
			if err != nil {
				return err
			}
			for kind, path := range map[string]string{"monitors": "/monitors/", "alert-channels": "/alert-channels/", "maintenance-windows": "/maintenance-windows/", "status-pages": "/status-pages/"} {
				var out struct {
					Data []map[string]any `json:"data"`
				}
				if err := c.Do(context.Background(), "GET", "/organizations/"+url.PathEscape(accOrg())+"/"+kind+"?per_page=100", nil, &out); err != nil {
					return err
				}
				for _, row := range out.Data {
					for _, key := range []string{"name", "title", "slug"} {
						if s, _ := row[key].(string); strings.HasPrefix(s, accPrefix) {
							if err := c.Do(context.Background(), "DELETE", path+fmt.Sprint(row["id"]), nil, nil); err != nil {
								return err
							}
							break
						}
					}
				}
			}
			return nil
		},
	})
}
