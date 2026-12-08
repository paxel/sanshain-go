package config

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sanshain.yaml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadConfig(t *testing.T) {
	path := writeConfig(t, `
sanshainUrl: http://localhost:8080
serviceName: test-service
provide:
  openApiFile: api.yaml
requires:
  - serviceName: other-service
    version: 1.2.0
    outputDirectory: api
    endpoints:
      - method: GET
        path: /health
`)

	cfg, err := LoadConfig(path, io.Discard, false)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if cfg.SanshainURL != "http://localhost:8080" {
		t.Errorf("expected http://localhost:8080, got %s", cfg.SanshainURL)
	}
	if cfg.ServiceName != "test-service" {
		t.Errorf("expected test-service, got %s", cfg.ServiceName)
	}
	if want := filepath.Join(filepath.Dir(path), "api.yaml"); cfg.Provide.OpenAPIFile != want {
		t.Errorf("expected %s, got %s", want, cfg.Provide.OpenAPIFile)
	}
	if len(cfg.Requires) != 1 {
		t.Fatalf("expected 1 require, got %d", len(cfg.Requires))
	}
	if cfg.Requires[0].Version != "1.2.0" {
		t.Errorf("expected pinned version 1.2.0, got %s", cfg.Requires[0].Version)
	}
}

// autoGa is off unless sanshain.yaml says true.
func TestLoadConfig_AutoGa(t *testing.T) {
	for yaml, want := range map[string]bool{"": false, "autoGa: true\n": true, "autoGa: false\n": false} {
		cfg, err := LoadConfig(writeConfig(t, "sanshainUrl: http://x\n"+yaml), io.Discard, false)
		if err != nil {
			t.Fatalf("%q: LoadConfig failed: %v", yaml, err)
		}
		if cfg.AutoGa != want {
			t.Errorf("%q: expected autoGa %v, got %v", yaml, want, cfg.AutoGa)
		}
	}
}

func TestLoadConfig_MissingRequireVersion(t *testing.T) {
	path := writeConfig(t, `
sanshainUrl: http://localhost:8080
serviceName: test-service
requires:
  - serviceName: user-service
    outputDirectory: api
    endpoints:
      - method: GET
        path: /health
`)

	_, err := LoadConfig(path, io.Discard, false)
	if err == nil {
		t.Fatal("expected error for missing version")
	}
	msg := err.Error()
	expected := "requires[0] (user-service): missing 'version' — Sanshain 2.0 pins exact versions; add version: 1.2.0 (list available: GET /producers/user-service/versions)"
	if msg != expected {
		t.Errorf("expected %q, got %q", expected, msg)
	}
}

func TestLoadConfig_BranchEraFieldsRejectedByName(t *testing.T) {
	cases := []struct {
		name     string
		yaml     string
		contains []string
	}{
		{
			name: "branch in requires",
			yaml: `
sanshainUrl: http://localhost:8080
serviceName: s
requires:
  - serviceName: user-service
    branch: main
    version: 1.0.0
    outputDirectory: api
    endpoints:
      - method: GET
        path: /health
`,
			contains: []string{
				"requires[0]",
				"'branch' is no longer supported",
				"branch model was removed in Sanshain 2.0",
				"'version' pin",
			},
		},
		{
			name: "branch in provide",
			yaml: `
sanshainUrl: http://localhost:8080
serviceName: s
provide:
  file: api.yaml
  branch: main
`,
			contains: []string{"provide", "'branch' is no longer supported"},
		},
		{
			name: "baseVersion in provides",
			yaml: `
sanshainUrl: http://localhost:8080
serviceName: s
provides:
  - file: api.yaml
    baseVersion: 5
`,
			contains: []string{
				"provides[0]",
				"'baseVersion' is no longer supported",
				"optimistic concurrency was removed in Sanshain 2.0",
			},
		},
		{
			name: "top-level timeout",
			yaml: `
sanshainUrl: http://localhost:8080
serviceName: s
timeout: 30
`,
			contains: []string{
				"'timeout' is no longer supported",
				"never waits",
			},
		},
		{
			name: "timeout in requires",
			yaml: `
sanshainUrl: http://localhost:8080
serviceName: s
requires:
  - serviceName: user-service
    version: 1.0.0
    timeout: 30
    outputDirectory: api
    endpoints:
      - method: GET
        path: /health
`,
			contains: []string{"requires[0]", "'timeout' is no longer supported"},
		},
		{
			name: "top-level releaseBranches",
			yaml: `
sanshainUrl: http://localhost:8080
serviceName: s
releaseBranches:
  - main
`,
			contains: []string{
				"'releaseBranches' is no longer supported",
				"SANSHAIN_GA=true",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeConfig(t, tc.yaml)
			_, err := LoadConfig(path, io.Discard, false)
			if err == nil {
				t.Fatal("expected branch-era field to be rejected")
			}
			for _, want := range tc.contains {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("expected error to contain %q, got %q", want, err.Error())
				}
			}
		})
	}
}

func TestValidateConfig(t *testing.T) {
	t.Run("Missing sanshainUrl", func(t *testing.T) {
		cfg := &SanshainConfig{ServiceName: "test"}
		if err := validateConfig(cfg); err == nil {
			t.Error("expected error for missing sanshainUrl")
		}
	})

	t.Run("Missing serviceName is allowed", func(t *testing.T) {
		cfg := &SanshainConfig{SanshainURL: "http://test"}
		if err := validateConfig(cfg); err != nil {
			t.Errorf("serviceName should be optional, got error: %v", err)
		}
	})
}

// A retired entry names its family via apiType alone — requiring a file would
// force projects to keep a dead spec on disk forever.
func TestLoadConfig_RetiredEntryNeedsNoFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sanshain.yaml")
	yaml := `
sanshainUrl: http://localhost:8080
serviceName: svc
provides:
  - apiType: asyncapi
    retired: true
`
	if err := os.WriteFile(path, []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path, io.Discard, false)
	if err != nil {
		t.Fatalf("a retired entry without a file must parse, got: %v", err)
	}
	if len(cfg.Provides) != 1 || !cfg.Provides[0].Retired || cfg.Provides[0].APIType != "asyncapi" {
		t.Errorf("unexpected config: %+v", cfg.Provides)
	}
}

// Relative paths resolve against the directory holding sanshain.yaml, never the
// working directory; absolute paths stay as they are.
func TestLoadConfig_PathsRelativeToConfigFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.MkdirAll(dir, 0750); err != nil {
		t.Fatal(err)
	}
	abs := filepath.Join(t.TempDir(), "abs.proto")
	path := filepath.Join(dir, "sanshain.yaml")
	content := `
sanshainUrl: http://localhost:8080
serviceName: svc
catalogInfo: catalog-info.yaml
provide:
  file: api/openapi.yaml
provides:
  - openApiFile: ../shared/openapi.yaml
    asyncApiFile: async.yaml
    protoFile: ` + abs + `
  - apiType: asyncapi
    retired: true
requires:
  - serviceName: other
    version: 1.0.0
    outputDirectory: gen/other
    endpoints:
      - method: GET
        path: /x
`
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadConfig(path, io.Discard, false)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	checks := []struct{ got, want string }{
		{cfg.CatalogInfo, filepath.Join(dir, "catalog-info.yaml")},
		{cfg.Provide.File, filepath.Join(dir, "api", "openapi.yaml")},
		{cfg.Provides[0].OpenAPIFile, filepath.Join(filepath.Dir(dir), "shared", "openapi.yaml")},
		{cfg.Provides[0].AsyncAPIFile, filepath.Join(dir, "async.yaml")},
		{cfg.Provides[0].ProtoFile, abs},
		{cfg.Provides[1].File, ""},
		{cfg.Requires[0].OutputDirectory, filepath.Join(dir, "gen", "other")},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("expected %q, got %q", c.want, c.got)
		}
	}
}

// SANSHAIN_URL beats the yaml sanshainUrl and makes it optional; without it
// the yaml value is used.
func TestLoadConfig_SanshainURLPrecedence(t *testing.T) {
	withURL := writeConfig(t, "sanshainUrl: http://from-yaml\nserviceName: svc\n")
	withoutURL := writeConfig(t, "serviceName: svc\n")

	t.Run("env beats yaml", func(t *testing.T) {
		t.Setenv("SANSHAIN_URL", "http://from-env")
		cfg, err := LoadConfig(withURL, io.Discard, false)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.SanshainURL != "http://from-env" {
			t.Errorf("expected env URL, got %s", cfg.SanshainURL)
		}
	})

	t.Run("yaml used when env unset", func(t *testing.T) {
		t.Setenv("SANSHAIN_URL", "")
		cfg, err := LoadConfig(withURL, io.Discard, false)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.SanshainURL != "http://from-yaml" {
			t.Errorf("expected yaml URL, got %s", cfg.SanshainURL)
		}
	})

	t.Run("env alone suffices", func(t *testing.T) {
		t.Setenv("SANSHAIN_URL", "http://from-env")
		cfg, err := LoadConfig(withoutURL, io.Discard, false)
		if err != nil {
			t.Fatalf("SANSHAIN_URL must satisfy the URL requirement, got %v", err)
		}
		if cfg.SanshainURL != "http://from-env" {
			t.Errorf("expected env URL, got %s", cfg.SanshainURL)
		}
	})

	t.Run("neither fails", func(t *testing.T) {
		t.Setenv("SANSHAIN_URL", "")
		if _, err := LoadConfig(withoutURL, io.Discard, false); err == nil {
			t.Error("expected an error without any URL")
		}
	})
}

func TestUnknownFields(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want []string
	}{
		{"single top-level", "sanshainUrl: http://x\ncatalogInf: a.yaml\n", []string{"catalogInf"}},
		{"provide object", "sanshainUrl: http://x\nprovide:\n  file: a.yaml\n  fiel: b.yaml\n", []string{"provide.fiel"}},
		{
			name: "several in file order, nested",
			yaml: `
sanshainUrl: http://x
catalogInf: a.yaml
provides:
  - file: a.yaml
  - file: b.yaml
    verison: 1
requires:
  - serviceName: o
    version: 1.0.0
    outputDirectroy: gen
    outputDirectory: gen
    endpoints:
      - method: GET
        path: /a
      - method: GET
        path: /b
      - methd: GET
        path: /c
zzz: 1
`,
			want: []string{"catalogInf", "provides[1].verison", "requires[0].outputDirectroy", "requires[0].endpoints[2].methd", "zzz"},
		},
		{
			name: "an extra key in an annotation is unknown",
			yaml: "sanshainUrl: http://x\nannotations:\n  - scope: system\n    name: a\n    value: x\n    label: y\n",
			want: []string{"annotations[0].label"},
		},
		{
			name: "outputFile on a requires entry is known",
			yaml: "sanshainUrl: http://x\nrequires:\n  - serviceName: o\n    outputFile: api.yaml\n",
			want: nil,
		},
		{
			name: "format on a requires entry is known",
			yaml: "sanshainUrl: http://x\nrequires:\n  - serviceName: o\n    apiType: asyncapi\n    format: openapi\n",
			want: nil,
		},
		{
			name: "known but unsupported fields are accepted silently",
			yaml: `
sanshainUrl: http://x
force: true
insecure: true
combine: true
catalogInfo: catalog-info.yaml
autoGa: true
provides:
  - file: a.yaml
    combine: true
`,
			want: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := unknownFields([]byte(tc.yaml))
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("expected %v, got %v", tc.want, got)
			}
		})
	}
}

// The cat appears as soon as the YAML parses: after the legacy rejection,
// before any other validation error the typo may cause.
func TestLoadConfig_CatBeforeOtherValidation(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		field   string
		wantErr string
	}{
		{"sanshainUrl typo", "sanshainUrll: http://x\nserviceName: svc\n", "'sanshainUrll'", "missing required field: sanshainUrl"},
		{"provide file typo", "sanshainUrl: http://x\nprovide: {fiel: a.yaml}\n", "'provide.fiel'", "at least one of file, openApiFile, asyncApiFile, or protoFile"},
		{"requires version typo", `
sanshainUrl: http://x
requires:
  - serviceName: o
    verison: 1.0.0
    outputDirectory: gen
    endpoints:
      - method: GET
        path: /a
`, "'requires[0].verison'", "missing 'version'"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SANSHAIN_URL", "")
			var warn bytes.Buffer
			_, err := LoadConfig(writeConfig(t, tc.yaml), &warn, false)
			want := "sanshain.yaml: unknown field " + tc.field + " - ignored"
			if !strings.Contains(warn.String(), want) {
				t.Errorf("expected cat with %q, got %q", want, warn.String())
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("expected the validation error %q after the cat, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestLoadConfig_StrictUnknownFailsBeforeOtherValidation(t *testing.T) {
	t.Setenv("SANSHAIN_URL", "")
	var warn bytes.Buffer
	_, err := LoadConfig(writeConfig(t, "strict: true\nsanshainUrll: http://x\n"), &warn, false)
	if !errors.Is(err, ErrUnknownFieldsStrict) {
		t.Errorf("expected the strict unknown-field error, got %v", err)
	}
	if !strings.Contains(warn.String(), "unknown field 'sanshainUrll' - rejected (strict)") {
		t.Errorf("unexpected cat %q", warn.String())
	}
}

// Under best effort from outside, a file that does not validate is broken:
// its own strict does not count, and the validation error is returned.
func TestLoadConfig_BestEffortInvalidFileIgnoresItsStrict(t *testing.T) {
	t.Setenv("SANSHAIN_URL", "")
	var warn bytes.Buffer
	_, err := LoadConfig(writeConfig(t, "strict: true\nsanshainUrll: http://x\n"), &warn, true)
	if err == nil || errors.Is(err, ErrUnknownFieldsStrict) || err.Error() != "missing required field: sanshainUrl" {
		t.Errorf("expected the validation error, got %v", err)
	}
	if !strings.Contains(warn.String(), "unknown field 'sanshainUrll' - ignored") {
		t.Errorf("unexpected cat %q", warn.String())
	}
}

// Under best effort a file that otherwise validates still fails over unknown
// fields because of its own strict.
func TestLoadConfig_BestEffortValidFileKeepsItsStrict(t *testing.T) {
	var warn bytes.Buffer
	_, err := LoadConfig(writeConfig(t, "strict: true\nsanshainUrl: http://x\ncatalogInf: x\n"), &warn, true)
	if !errors.Is(err, ErrUnknownFieldsStrict) {
		t.Errorf("expected the strict unknown-field error, got %v", err)
	}
	if !strings.Contains(warn.String(), "unknown field 'catalogInf' - rejected (strict)") {
		t.Errorf("unexpected cat %q", warn.String())
	}
}

func TestLoadConfig_NoCatWithoutUnknownFields(t *testing.T) {
	var warn bytes.Buffer
	if _, err := LoadConfig(writeConfig(t, "sanshainUrl: http://x\nforce: true\ninsecure: true\n"), &warn, false); err != nil {
		t.Fatal(err)
	}
	if warn.Len() != 0 {
		t.Errorf("expected no cat, got %q", warn.String())
	}
}

func TestLoadConfig_LegacyFieldErrorsBeforeUnknownFields(t *testing.T) {
	var warn bytes.Buffer
	path := writeConfig(t, "sanshainUrl: http://x\ncatalogInf: a.yaml\nbaseVersion: 3\n")
	if _, err := LoadConfig(path, &warn, false); err == nil || !strings.Contains(err.Error(), "'baseVersion' is no longer supported") {
		t.Errorf("expected the legacy rejection, got %v", err)
	}
	if warn.Len() != 0 {
		t.Errorf("no cat may precede the legacy error, got %q", warn.String())
	}
}

func TestPuzzledCat(t *testing.T) {
	single := "   /\\_/\\  ?\n  ( O_o )   sanshain.yaml: unknown field 'catalogInf' - ignored\n ---U-U---\n"
	if got := PuzzledCat([]string{"catalogInf"}, false); got != single {
		t.Errorf("expected\n%s\ngot\n%s", single, got)
	}
	several := "   /\\_/\\  ?\n  ( O_o )   sanshain.yaml: unknown fields 'catalogInf', 'requires[0].verison' - ignored\n ---U-U---\n"
	if got := PuzzledCat([]string{"catalogInf", "requires[0].verison"}, false); got != several {
		t.Errorf("expected\n%s\ngot\n%s", several, got)
	}
	strict := "   /\\_/\\  ?\n  ( O_o )   sanshain.yaml: unknown field 'catalogInf' - rejected (strict)\n ---U-U---\n"
	if got := PuzzledCat([]string{"catalogInf"}, true); got != strict {
		t.Errorf("expected\n%s\ngot\n%s", strict, got)
	}
}

func TestLoadConfig_Annotations(t *testing.T) {
	cfg, err := LoadConfig(writeConfig(t, `
sanshainUrl: http://x
annotations:
  - scope: version
    name: requirements
    value: "http://solar.system/id-{{AREA}}/requirements/{{ID}}"
  - scope: system
    name: jenkins
    value: "https://jenkins.corp/job/payments"
`), io.Discard, false)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	want := []Annotation{
		{Scope: "version", Name: "requirements", Value: "http://solar.system/id-{{AREA}}/requirements/{{ID}}"},
		{Scope: "system", Name: "jenkins", Value: "https://jenkins.corp/job/payments"},
	}
	if len(cfg.Annotations) != 2 || cfg.Annotations[0] != want[0] || cfg.Annotations[1] != want[1] {
		t.Errorf("expected %v, got %v", want, cfg.Annotations)
	}
	for _, yaml := range []string{"", "annotations:\n", "annotations: []\n"} {
		cfg, err := LoadConfig(writeConfig(t, "sanshainUrl: http://x\n"+yaml), io.Discard, false)
		if err != nil || len(cfg.Annotations) != 0 {
			t.Errorf("%q: expected no annotations, got %v, %v", yaml, cfg, err)
		}
	}
}

// A missing field, another type or another scope is a config error naming
// the entry; nothing is converted.
func TestLoadConfig_MalformedAnnotation(t *testing.T) {
	cases := []struct {
		entries string
		want    string
	}{
		{"\n  - scope: system\n    name: jenkins\n", "annotations[0] (jenkins): missing 'value'"},
		{"\n  - scope: system\n    value: x\n", "annotations[0]: missing 'name'"},
		{"\n  - scope: system\n    name: a\n    value: x\n  - name: b\n    value: y\n", "annotations[1] (b): missing 'scope'"},
		{"\n  - scope: system\n    name: a\n    value:\n", "annotations[0] (a): missing 'value'"},
		{"\n  - scope: system\n    name: build\n    value: 42\n", "annotations[0] (build): 'value' must be a string"},
		{"\n  - scope: system\n    name: flag\n    value: true\n", "annotations[0] (flag): 'value' must be a string"},
		{"\n  - scope: system\n    name: 7\n    value: x\n", "annotations[0]: 'name' must be a string"},
		{"\n  - scope: system\n    name: l\n    value: [a]\n", "annotations[0] (l): 'value' must be a string"},
		{"\n  - scope: product\n    name: a\n    value: x\n", "annotations[0] (a): scope 'product' is not supported — use version or system"},
		{" jenkins\n", "annotations: must be a list of entries with scope, name and value"},
		{"\n  - jenkins\n", "annotations[0]: must be an entry with scope, name and value"},
	}
	for _, tc := range cases {
		_, err := LoadConfig(writeConfig(t, "sanshainUrl: http://x\nannotations:"+tc.entries), io.Discard, false)
		if err == nil || err.Error() != tc.want {
			t.Errorf("%q: expected %q, got %v", tc.entries, tc.want, err)
		}
	}
}

// An unknown apiType is a configuration error at load, on a provide and on a
// require alike; every accepted spelling loads.
func TestLoadConfig_UnknownAPIType(t *testing.T) {
	entry := func(provideType, requireType string) string {
		return "sanshainUrl: http://localhost:3000\nserviceName: svc\nprovides:\n  - file: api.yaml\n    apiType: " + provideType +
			"\nrequires:\n  - serviceName: users\n    apiType: " + requireType +
			"\n    version: 1.0.0\n    outputDirectory: gen\n    endpoints:\n      - method: GET\n        path: /x\n"
	}
	for _, apiType := range []string{"openapi", "asyncapi", "proto", "grpc"} {
		if _, err := LoadConfig(writeConfig(t, entry(apiType, apiType)), io.Discard, false); err != nil {
			t.Errorf("apiType %s must load, got %v", apiType, err)
		}
	}
	cases := map[string]string{
		"provide[0]: unsupported apiType: raml":          entry("raml", "openapi"),
		"requires[0] (users): unsupported apiType: raml": entry("openapi", "raml"),
	}
	for want, yaml := range cases {
		_, err := LoadConfig(writeConfig(t, yaml), io.Discard, false)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("expected %q, got %v", want, err)
		}
	}
}

func hashOf(requires ...RequireConfig) string {
	return (&SanshainConfig{Requires: requires}).RequiresHash()
}

// The test vector all five clients share.
func TestRequiresHash_Vector(t *testing.T) {
	got := hashOf(
		RequireConfig{ServiceName: "orders", Version: "2.5.0", Endpoints: []EndpointConfig{{Method: "GET", Path: "/orders"}}},
		RequireConfig{ServiceName: "billing", Version: "1.0.0", Endpoints: []EndpointConfig{{Method: "POST", Path: "/invoices"}}},
	)
	if got != "9ec074b7c58fcb5bf4dae1e12d285a617adf3310785b31d33ac4e0820afa35ca" {
		t.Errorf("got %s", got)
	}
}

func TestRequiresHash_Invariants(t *testing.T) {
	orders := RequireConfig{ServiceName: "orders", Version: "2.5.0", OutputDirectory: "a", Endpoints: []EndpointConfig{{Method: "GET", Path: "/orders"}, {Method: "GET", Path: "/x"}}}
	base := hashOf(orders)
	if len(base) != 64 || strings.ToLower(base) != base {
		t.Fatalf("want 64 lower-case hex digits, got %q", base)
	}

	same := map[string]RequireConfig{
		"endpoint order":    {ServiceName: "orders", Version: "2.5.0", Endpoints: []EndpointConfig{{Method: "GET", Path: "/x"}, {Method: "GET", Path: "/orders"}}},
		"method case":       {ServiceName: "orders", Version: "2.5.0", Endpoints: []EndpointConfig{{Method: "get", Path: "/orders"}, {Method: "Get", Path: "/x"}}},
		"apiType openapi":   {ServiceName: "orders", APIType: "OpenAPI", Version: "2.5.0", Endpoints: orders.Endpoints},
		"outputDirectory":   {ServiceName: "orders", Version: "2.5.0", OutputDirectory: "b", Endpoints: orders.Endpoints},
		"repeated endpoint": {ServiceName: "orders", Version: "2.5.0", Endpoints: append([]EndpointConfig{{Method: "GET", Path: "/x"}}, orders.Endpoints...)},
	}
	for name, req := range same {
		if got := hashOf(req); got != base {
			t.Errorf("%s must not change the hash", name)
		}
	}
	named := "api.yaml"
	if got := hashOf(RequireConfig{ServiceName: "orders", Version: "2.5.0", OutputFile: &named, Endpoints: orders.Endpoints}); got != base {
		t.Error("outputFile must not change the hash")
	}
	split := []RequireConfig{
		{ServiceName: "orders", Version: "2.5.0", Endpoints: orders.Endpoints[1:]},
		{ServiceName: "orders", Version: "2.5.0", Endpoints: orders.Endpoints[:1]},
	}
	if hashOf(split...) != base {
		t.Error("the entries an endpoint stands in must not change the hash")
	}

	differ := map[string]RequireConfig{
		"version as written": {ServiceName: "orders", Version: "v2.5.0", Endpoints: orders.Endpoints},
		"path":               {ServiceName: "orders", Version: "2.5.0", Endpoints: []EndpointConfig{{Method: "GET", Path: "/Orders"}, {Method: "GET", Path: "/x"}}},
		"apiType":            {ServiceName: "orders", APIType: "asyncapi", Version: "2.5.0", Endpoints: orders.Endpoints},
	}
	for name, req := range differ {
		if got := hashOf(req); got == base {
			t.Errorf("%s must change the hash", name)
		}
	}

	// grpc is proto, and only openapi methods are upper-cased.
	proto := RequireConfig{ServiceName: "s", APIType: "proto", Version: "1.0.0", Endpoints: []EndpointConfig{{Method: "GetOrder", Path: "orders.Orders"}}}
	grpc := proto
	grpc.APIType = "grpc"
	if hashOf(grpc) != hashOf(proto) {
		t.Error("grpc must hash as proto")
	}
	upper := proto
	upper.Endpoints = []EndpointConfig{{Method: "GETORDER", Path: "orders.Orders"}}
	if hashOf(upper) == hashOf(proto) {
		t.Error("a proto method is hashed as written")
	}

	if got := hashOf(); got != "" {
		t.Errorf("no endpoints, no hash: got %q", got)
	}
	if got := hashOf(RequireConfig{ServiceName: "orders", Version: "1.0.0"}); got != "" {
		t.Errorf("an entry without endpoints adds nothing: got %q", got)
	}
}

func TestCanonicalAPIType(t *testing.T) {
	for in, want := range map[string]string{"": "openapi", "openapi": "openapi", "AsyncAPI": "asyncapi", "grpc": "proto", "GRPC": "proto", "proto": "proto"} {
		if got := (RequireConfig{APIType: in}).CanonicalAPIType(); got != want {
			t.Errorf("%q: want %q, got %q", in, want, got)
		}
	}
}

// The hash takes the version as written in sanshain.yaml: an unquoted 1.10 is
// "1.10", not the number 1.1.
func TestRequiresHash_VersionAsWritten(t *testing.T) {
	hashFor := func(version string) string {
		t.Helper()
		cfg, err := LoadConfig(writeConfig(t, `
sanshainUrl: http://localhost:8080
serviceName: svc
requires:
  - serviceName: orders
    version: `+version+`
    outputDirectory: api
    endpoints:
      - method: GET
        path: /orders
`), io.Discard, false)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.RequiresHash()
	}
	unquoted, quoted, other := hashFor("1.10"), hashFor(`"1.10"`), hashFor("1.1")
	if unquoted != quoted {
		t.Errorf("unquoted 1.10 must hash as \"1.10\": %s != %s", unquoted, quoted)
	}
	if unquoted == other {
		t.Error("1.10 must not hash as 1.1")
	}
}

// FileName is outputFile as written when set, else the computed name: the
// service name for one endpoint, _bundle for more, .proto for proto.
func TestRequireConfig_FileName(t *testing.T) {
	named := "orders-api.yaml"
	one := []EndpointConfig{{Method: "GET", Path: "/a"}}
	two := []EndpointConfig{{Method: "GET", Path: "/a"}, {Method: "GET", Path: "/b"}}
	cases := []struct {
		req  RequireConfig
		want string
	}{
		{RequireConfig{ServiceName: "orders", Endpoints: one}, "orders.yaml"},
		{RequireConfig{ServiceName: "orders", Endpoints: two}, "orders_bundle.yaml"},
		{RequireConfig{ServiceName: "orders", APIType: "grpc", Endpoints: one}, "orders.proto"},
		{RequireConfig{ServiceName: "orders", APIType: "proto", Endpoints: two}, "orders_bundle.proto"},
		{RequireConfig{ServiceName: "orders", OutputFile: &named, Endpoints: one}, "orders-api.yaml"},
		{RequireConfig{ServiceName: "orders", APIType: "proto", OutputFile: &named, Endpoints: two}, "orders-api.yaml"},
	}
	for _, tc := range cases {
		if got := tc.req.FileName(); got != tc.want {
			t.Errorf("%+v: want %q, got %q", tc.req, tc.want, got)
		}
	}
}

// requiresEntry is a requires entry of service at 1.0.0 with the extra lines
// (outputDirectory and outputFile) and the given number of GET endpoints.
func requiresEntry(service, extra string, endpoints int) string {
	entry := "  - serviceName: " + service + "\n    version: 1.0.0\n" + extra + "    endpoints:\n"
	for i := range endpoints {
		entry += "      - method: GET\n        path: /p" + strings.Repeat("x", i) + "\n"
	}
	return entry
}

// outputFile is read as written; a value that is not a plain file name is
// refused by name when the file is read.
func TestLoadConfig_OutputFile(t *testing.T) {
	head := "sanshainUrl: http://localhost:8080\nserviceName: svc\nrequires:\n"
	cfg, err := LoadConfig(writeConfig(t, head+requiresEntry("users", "    outputDirectory: gen\n    outputFile: users-api.yaml\n", 2)), io.Discard, false)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if got := cfg.Requires[0].FileName(); got != "users-api.yaml" {
		t.Errorf("expected users-api.yaml, got %q", got)
	}
	cfg, err = LoadConfig(writeConfig(t, head+requiresEntry("users", "    outputDirectory: gen\n", 1)), io.Discard, false)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if cfg.Requires[0].OutputFile != nil {
		t.Errorf("expected no outputFile, got %q", *cfg.Requires[0].OutputFile)
	}

	for _, value := range []string{"api/users.yaml", `api\users.yaml`, "/users.yaml", ".", "..", "", "  "} {
		yaml := head + requiresEntry("users", "    outputDirectory: gen\n    outputFile: '"+value+"'\n", 1)
		_, err := LoadConfig(writeConfig(t, yaml), io.Discard, false)
		want := "requires[0] (users): outputFile '" + value + "' is not a plain file name"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: expected %q, got %v", value, want, err)
		}
	}
}

// Two entries that write the same file are refused, naming both, whether the
// name comes from outputFile or is computed; the directories are compared
// resolved.
func TestLoadConfig_OutputFileCollision(t *testing.T) {
	head := "sanshainUrl: http://localhost:8080\nserviceName: svc\nrequires:\n"
	cases := []struct {
		name  string
		yaml  string
		clash string
	}{
		{"both outputFile", requiresEntry("users", "    outputDirectory: gen\n    outputFile: api.yaml\n", 1) + requiresEntry("orders", "    outputDirectory: ./gen/\n    outputFile: api.yaml\n", 2), "api.yaml"},
		{"outputFile against a computed name", requiresEntry("users", "    outputDirectory: gen\n", 1) + requiresEntry("orders", "    outputDirectory: gen\n    outputFile: users.yaml\n", 2), "users.yaml"},
	}
	for _, tc := range cases {
		path := writeConfig(t, head+tc.yaml)
		_, err := LoadConfig(path, io.Discard, false)
		want := "requires[0] (users) and requires[1] (orders) both write " + filepath.Join(filepath.Dir(path), "gen", tc.clash)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: expected %q, got %v", tc.name, want, err)
		}
	}

	distinct := requiresEntry("users", "    outputDirectory: gen\n    outputFile: users-a.yaml\n", 1) +
		requiresEntry("users", "    outputDirectory: gen\n    outputFile: users-b.yaml\n", 1) +
		requiresEntry("users", "    outputDirectory: gen\n", 1)
	if _, err := LoadConfig(writeConfig(t, head+distinct), io.Discard, false); err != nil {
		t.Errorf("distinct files must load, got %v", err)
	}
}
