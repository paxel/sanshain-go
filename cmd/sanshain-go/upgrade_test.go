package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paxel/sanshain-go/v2/internal/api"
	"github.com/paxel/sanshain-go/v2/internal/config"
)

const pins = "# the pins\nserviceName: shop\nrequires:\n  - serviceName: orders   # the order API\n    version: \"1.0.0\"\n    outputDirectory: gen\n    endpoints:\n      - method: GET\n        path: /v1/orders\n      - { method: GET, path: \"/v1/orders/{id}\" }\n  - serviceName: billing\n    version: 2.0.0\n    outputDirectory: gen\n    endpoints: [{ method: POST, path: /invoices }]\n"

func replacement(method, path, toMethod, toPath string) api.PlannedReplacement {
	return api.PlannedReplacement{Method: method, Path: path, ReplacedBy: api.PlannedEndpoint{Method: toMethod, Path: toPath}}
}

func TestApplyYamlMovesChangesOnlyTheValues(t *testing.T) {
	moved, err := applyYamlMoves(pins, []yamlMove{{index: 0, version: "1.4.0",
		endpoints: []api.PlannedReplacement{replacement("GET", "/v1/orders/{id}", "POST", "/v2/orders/lookup")}}})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer("version: \"1.0.0\"", "version: \"1.4.0\"",
		"{ method: GET, path: \"/v1/orders/{id}\" }", "{ method: POST, path: \"/v2/orders/lookup\" }").Replace(pins)
	if moved != want {
		t.Errorf("got\n%s\nwant\n%s", moved, want)
	}
	moved, err = applyYamlMoves(pins, []yamlMove{{index: 0, version: "1.4.0",
		endpoints: []api.PlannedReplacement{replacement("GET", "/v1/orders", "POST", "/v2/orders")}}})
	if err != nil || !strings.Contains(moved, "      - method: POST\n        path: /v2/orders\n") {
		t.Errorf("block style not moved: %v\n%s", err, moved)
	}
	moved, err = applyYamlMoves(pins, []yamlMove{{index: 1, version: "2.1.0"}})
	if err != nil || !strings.Contains(moved, "    version: 2.1.0\n") {
		t.Errorf("second require not moved: %v\n%s", err, moved)
	}
}

func TestApplyYamlMovesKeepsCrlfAndRefusesWhatTheFileLacks(t *testing.T) {
	crlf := "requires:\r\n  - serviceName: a\r\n    version: 1.0.0\r\n"
	moved, err := applyYamlMoves(crlf, []yamlMove{{index: 0, version: "1.1.0"}})
	if err != nil || moved != "requires:\r\n  - serviceName: a\r\n    version: 1.1.0\r\n" {
		t.Errorf("crlf: %v %q", err, moved)
	}
	if _, err := applyYamlMoves(crlf, []yamlMove{{index: 2, version: "1.1.0"}}); err == nil {
		t.Error("a missing require must fail")
	}
	if _, err := applyYamlMoves(crlf, []yamlMove{{index: 0, version: "1.1.0",
		endpoints: []api.PlannedReplacement{replacement("GET", "/nope", "GET", "/new")}}}); err == nil {
		t.Error("a missing path must fail")
	}
}

func TestUpgradeCommandMovesSanshainYaml(t *testing.T) {
	var sent map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/upgrade-plan" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &sent)
		_, _ = w.Write([]byte(`{"plan":[{"producername":"orders","version":"1.0.0","found":true,"upgrade":"1.4.0","replaced":[]},{"producername":"billing","version":"2.0.0","found":true,"upgrade":null,"replaced":[]}]}`))
	}))
	defer ts.Close()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "sanshain.yaml")
	writeFile(t, cfgPath, "sanshainUrl: "+ts.URL+"\n"+pins)

	stdout, _, code := runMain(t, nil, "--config", cfgPath, "upgrade")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stdout)
	}
	raw, err := os.ReadFile(cfgPath) //nolint:gosec // G304: the test's own file
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "version: \"1.4.0\"") || !strings.Contains(string(raw), "# the order API") {
		t.Errorf("sanshain.yaml not moved as text:\n%s", raw)
	}
	if !strings.Contains(stdout, "( o.o )  !  upgrade available") || !strings.Contains(stdout, "orders 1.0.0 -> 1.4.0") {
		t.Errorf("unexpected output: %s", stdout)
	}
	requires, _ := sent["requires"].([]any)
	if len(requires) != 2 {
		t.Errorf("expected both requires sent, got %v", sent)
	}
}

func TestUpgradeCommandLeavesTheFileForAnOlderService(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()
	cfgPath := filepath.Join(t.TempDir(), "sanshain.yaml")
	content := "sanshainUrl: " + ts.URL + "\n" + pins
	writeFile(t, cfgPath, content)
	stdout, stderr, code := runMain(t, nil, "--config", cfgPath, "upgrade")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stdout)
	}
	raw, _ := os.ReadFile(cfgPath) //nolint:gosec // G304: the test's own file
	if string(raw) != content {
		t.Error("the file must stay")
	}
	if !strings.Contains(stdout+stderr, "has no upgrade plan (needs 2.20.0)") {
		t.Errorf("expected the warning, got %s %s", stdout, stderr)
	}
}

func TestARequirePrintsTheUpgradeNoticeUnderTheAlertCat(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Sanshain-Upgrade", "1.5.0")
		_, _ = w.Write([]byte("openapi: 3.0.3\n"))
	}))
	defer ts.Close()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "sanshain.yaml")
	writeFile(t, cfgPath, "sanshainUrl: "+ts.URL+"\nserviceName: shop\nstrict: true\nrequires:\n  - serviceName: orders\n    version: 1.0.0\n    outputDirectory: gen\n    endpoints: [{ method: GET, path: /orders }]\n")
	stdout, _, code := runMain(t, nil, "--config", cfgPath, "require")
	if code != 0 {
		t.Fatalf("a proposal must not fail a strict build: %d %s", code, stdout)
	}
	want := "Sanshain: orders 1.0.0 -> 1.5.0 breaks none of your endpoints. Run 'sanshain-go upgrade' to move sanshain.yaml."
	if !strings.Contains(stdout, api.AlertCat) || !strings.Contains(stdout, want) {
		t.Errorf("unexpected output: %s", stdout)
	}
}

func TestHandleUpgradeBranches(t *testing.T) {
	answer := `{"plan":[{"upgrade":null}]}`
	status := http.StatusOK
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	defer ts.Close()
	client := api.NewSanshainClient(ts.URL, "", false)
	cfgPath := filepath.Join(t.TempDir(), "sanshain.yaml")
	writeFile(t, cfgPath, pins)
	cfg := &config.SanshainConfig{Requires: []config.RequireConfig{{ServiceName: "orders", Version: "1.0.0",
		Endpoints: []config.EndpointConfig{{Method: "GET", Path: "/v1/orders"}}}}}

	if err := handleUpgrade(client, &config.SanshainConfig{}, cfgPath); err != nil {
		t.Errorf("no requires: %v", err)
	}
	if err := handleUpgrade(client, cfg, cfgPath); err != nil {
		t.Errorf("nothing to move: %v", err)
	}
	answer = `{"plan":[{"producername":"orders","version":"1.0.0","upgrade":"1.4.0","replaced":[{"method":"GET","path":"/v1/orders","replaced_by":{"method":"GET","path":"/v2/orders"}}]}]}`
	if err := handleUpgrade(client, cfg, cfgPath); err != nil {
		t.Fatalf("move: %v", err)
	}
	raw, _ := os.ReadFile(cfgPath) //nolint:gosec // G304: the test's own file
	if !strings.Contains(string(raw), "path: /v2/orders") {
		t.Errorf("not moved:\n%s", raw)
	}
	answer = `{"plan":[{"upgrade":"9.9.9","replaced":[{"method":"GET","path":"/gone","replaced_by":{"method":"GET","path":"/x"}}]}]}`
	if err := handleUpgrade(client, cfg, cfgPath); err == nil {
		t.Error("a path the file lacks must fail")
	}
	status, answer = http.StatusInternalServerError, "boom"
	if err := handleUpgrade(client, cfg, cfgPath); err == nil {
		t.Error("a failed plan must fail")
	}
	if err := handleUpgrade(client, cfg, filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Error("a missing file must fail")
	}
}

func TestApplyYamlMovesPicksTheEndpointByMethodAndPathAndSkipsComments(t *testing.T) {
	text := "requires:\n  - serviceName: a\n    # version: 0.0.1\n    version: 1.0.0\n    endpoints:\n      - method: GET\n        path: /orders\n      - method: POST\n        # path: /orders\n        path: /orders\n      - { method: GET, path: /x }\n      - { path: /x, method: PUT }\n"
	moved, err := applyYamlMoves(text, []yamlMove{{index: 0, version: "1.1.0", endpoints: []api.PlannedReplacement{
		replacement("POST", "/orders", "PUT", "/v2/orders"), replacement("PUT", "/x", "PATCH", "/y")}}})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer("    version: 1.0.0", "    version: 1.1.0",
		"      - method: POST\n        # path: /orders\n        path: /orders\n", "      - method: PUT\n        # path: /orders\n        path: /v2/orders\n",
		"{ path: /x, method: PUT }", "{ path: /y, method: PATCH }").Replace(text)
	if moved != want {
		t.Errorf("got\n%s\nwant\n%s", moved, want)
	}
	if _, err := applyYamlMoves(text, []yamlMove{{index: 0, version: "1.1.0", endpoints: []api.PlannedReplacement{replacement("DELETE", "/orders", "GET", "/z")}}}); err == nil {
		t.Error("a method the path does not have must fail")
	}
}

func TestReplaceMethodNearRefusesAFarMethod(t *testing.T) {
	text := "requires:\n  - serviceName: a\n    version: 1.0.0\n    endpoints:\n      - path: /x\nstrict: true\n"
	if _, err := applyYamlMoves(text, []yamlMove{{index: 0, version: "1.1.0", endpoints: []api.PlannedReplacement{replacement("GET", "/x", "POST", "/y")}}}); err == nil {
		t.Error("a method far from its path must fail")
	}
	moved, err := applyYamlMoves(text, []yamlMove{{index: 0, version: "1.1.0"}})
	if err != nil || !strings.HasSuffix(moved, "strict: true\n") {
		t.Errorf("keys after requires: %v %q", err, moved)
	}
	if isTopLevelKey("") || isTopLevelKey("1abc: x") || isTopLevelKey("a b: x") {
		t.Error("not top-level keys")
	}
}

func TestEndpointMethodEdges(t *testing.T) {
	// A flow entry without a method, and one left open, are no match.
	for _, text := range []string{
		"requires:\n  - serviceName: a\n    version: 1.0.0\n    endpoints: [{ path: /x }]\n",
		"requires:\n  - serviceName: a\n    version: 1.0.0\n    endpoints: [{ path: /x\n",
		"requires:\n  - serviceName: a\n    version: 1.0.0\n    endpoints:\n      - path: /x\n        # method: GET\n",
	} {
		if _, err := applyYamlMoves(text, []yamlMove{{index: 0, version: "1.1.0", endpoints: []api.PlannedReplacement{replacement("GET", "/x", "GET", "/y")}}}); err == nil {
			t.Errorf("no method must fail:\n%s", text)
		}
	}
	// The method after the path in a block entry moves too.
	text := "requires:\n  - serviceName: a\n    version: 1.0.0\n    endpoints:\n      - path: /x\n        method: GET\n"
	moved, err := applyYamlMoves(text, []yamlMove{{index: 0, version: "1.1.0", endpoints: []api.PlannedReplacement{replacement("GET", "/x", "POST", "/y")}}})
	if err != nil || !strings.Contains(moved, "      - path: /y\n        method: POST\n") {
		t.Errorf("got %v\n%s", err, moved)
	}
}
