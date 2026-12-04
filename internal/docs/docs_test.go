package docs

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	provpkg "github.com/12happyhq/terraform-provider-twelvehappy/internal/provider"
)

const root = "../.." // the repository root, from internal/docs

func norm(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// The pages in docs/ are what `go run ./tools/gendocs` writes: change a schema,
// a description or an example and this fails until they are regenerated.
func TestCheckedInPagesAreCurrent(t *testing.T) {
	pages, err := Generate(root)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range pages {
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if err != nil {
			t.Errorf("%s is missing: run `go run ./tools/gendocs`", path)
			continue
		}
		if norm(string(got)) != want {
			t.Errorf("%s is out of date: run `go run ./tools/gendocs`", path)
		}
	}
	if len(pages) != 8 {
		t.Errorf("expected a page for the provider, 5 resources and 2 data sources, got %d", len(pages))
	}
}

// What the pages must never claim (Trello #247): no "instant", no "real-time", no "everything as code".
func TestDocsMakeNoOverclaims(t *testing.T) {
	banned := regexp.MustCompile(`(?i)\binstant(ly)?\b|real-?time|everything as code|zero.downtime`)
	var files []string
	if err := filepath.Walk(filepath.Join(root, "docs"), func(p string, i os.FileInfo, _ error) error {
		if i != nil && !i.IsDir() {
			files = append(files, p)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	files = append(files, filepath.Join(root, "README.md"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := banned.FindString(string(b)); m != "" {
			t.Errorf("%s says %q", f, m)
		}
	}
}

func TestTheGuideContainsTheCompleteExampleVerbatim(t *testing.T) {
	ex, err := os.ReadFile(filepath.Join(root, "examples/complete/main.tf"))
	if err != nil {
		t.Fatal(err)
	}
	// Without the first comment line, which is the page's own heading.
	body := norm(string(ex))
	body = body[strings.Index(body, "\n")+1:]
	guide, _ := os.ReadFile(filepath.Join(root, "docs/guides/getting-started.md"))
	if !strings.Contains(norm(string(guide)), strings.TrimSpace(body)) {
		t.Error("docs/guides/getting-started.md does not contain examples/complete/main.tf")
	}
	if n := strings.Count(strings.TrimSpace(body), "\n") + 1; n > 40 {
		t.Errorf("the example is %d lines; it is called \"about 20\"", n)
	}
}

// ---- examples: the stand-in for `terraform validate` where there is no binary ------------

type kind struct {
	required map[string]bool
	attrs    map[string]bool
	blocks   map[string]bool
}

func schemas(t *testing.T) (res, data map[string]kind) {
	t.Helper()
	ctx := context.Background()
	p := provpkg.New("t")()
	res, data = map[string]kind{}, map[string]kind{}
	for _, f := range p.Resources(ctx) {
		r := f()
		var m resource.MetadataResponse
		r.Metadata(ctx, resource.MetadataRequest{ProviderTypeName: "twelvehappy"}, &m)
		var s resource.SchemaResponse
		r.Schema(ctx, resource.SchemaRequest{}, &s)
		k := kind{required: map[string]bool{}, attrs: map[string]bool{}, blocks: map[string]bool{}}
		for n, a := range s.Schema.Attributes {
			k.attrs[n] = !a.IsComputed() || a.IsOptional() // a Read-Only attribute cannot be written
			if a.IsRequired() {
				k.required[n] = true
			}
		}
		for n := range s.Schema.Blocks {
			k.blocks[n] = true
		}
		res[m.TypeName] = k
	}
	for _, f := range p.DataSources(ctx) {
		d := f()
		var m datasource.MetadataResponse
		d.Metadata(ctx, datasource.MetadataRequest{ProviderTypeName: "twelvehappy"}, &m)
		var s datasource.SchemaResponse
		d.Schema(ctx, datasource.SchemaRequest{}, &s)
		k := kind{required: map[string]bool{}, attrs: map[string]bool{}, blocks: map[string]bool{}}
		for n, a := range s.Schema.Attributes {
			k.attrs[n] = !a.IsComputed() || a.IsOptional()
			if a.IsRequired() {
				k.required[n] = true
			}
		}
		data[m.TypeName] = k
	}
	return res, data
}

// Every example parses, and every resource and data source block in it uses only
// attributes and blocks that exist (and can be written), and sets every required one.
func TestExamplesMatchTheSchemas(t *testing.T) {
	res, data := schemas(t)
	var files []string
	if err := filepath.Walk(filepath.Join(root, "examples"), func(p string, i os.FileInfo, _ error) error {
		if i != nil && strings.HasSuffix(p, ".tf") {
			files = append(files, p)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(files) < 9 {
		t.Fatalf("found only %d examples", len(files))
	}

	covered := map[string]bool{}
	for _, f := range files {
		src, _ := os.ReadFile(f)
		file, diags := hclsyntax.ParseConfig(src, f, hcl.InitialPos)
		if diags.HasErrors() {
			t.Errorf("%s: %v", f, diags)
			continue
		}
		for _, b := range file.Body.(*hclsyntax.Body).Blocks {
			var k kind
			var ok bool
			switch b.Type {
			case "resource":
				k, ok = res[b.Labels[0]]
			case "data":
				k, ok = data[b.Labels[0]]
			default:
				continue
			}
			if !ok {
				t.Errorf("%s: %s %q is not in the provider", f, b.Type, b.Labels[0])
				continue
			}
			covered[b.Labels[0]] = true
			seen := map[string]bool{}
			for name := range b.Body.Attributes {
				seen[name] = true
				if writable, exists := k.attrs[name]; !exists || !writable {
					t.Errorf("%s: %s.%s has no writable attribute %q", f, b.Labels[0], b.Labels[1], name)
				}
			}
			for _, nb := range b.Body.Blocks {
				seen[nb.Type] = true
				if !k.blocks[nb.Type] {
					t.Errorf("%s: %s.%s has no block %q", f, b.Labels[0], b.Labels[1], nb.Type)
				}
			}
			for name := range k.required {
				if !seen[name] {
					t.Errorf("%s: %s.%s does not set the required %q", f, b.Labels[0], b.Labels[1], name)
				}
			}
		}
	}
	for name := range res {
		if !covered[name] {
			t.Errorf("no example uses %s", name)
		}
	}
	for name := range data {
		if !covered[name] {
			t.Errorf("no example uses data source %s", name)
		}
	}
}
