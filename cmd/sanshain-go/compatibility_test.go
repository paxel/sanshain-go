package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/paxel/sanshain-go/v2/internal/api"
	"github.com/paxel/sanshain-go/v2/internal/config"
)

const refusedReport = `{"producername":"svc","api_type":"openapi","version":"1.1.0","stability":"snapshot","accepted":false,` +
	`"rule":"breaking_without_major","baseline":{"version":"1.0.0","stability":"ga"},"impact":"major",` +
	`"explanation":"A field was removed, which needs a new major.",` +
	`"breaks":[{"kind":"response_field_removed","location":"GET /v1/orders 200","message":"id is gone"}],` +
	`"proposals":[{"method":"GET","path":"/v1/orders","new_path":"/v2/orders","text":"Keep GET /v1/orders as the GA has it.","yaml":"paths:\n  /v2/orders:\n    get: {}"}]}`

const acceptedReport = `{"producername":"svc","api_type":"asyncapi","version":"1.0.1","stability":"snapshot","accepted":true,` +
	`"baseline":null,"explanation":"No GA to compare with.","breaks":[]}`

// reportServer refuses every provide with conflict and answers the report
// with the status and body report gives for the request's api_type; it counts
// the report requests.
func reportServer(t *testing.T, conflict string, report func(apiType string) (int, string)) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var reports atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/version":
			_, _ = w.Write([]byte(`{"version":"2.22.0"}`))
		case r.URL.Path == "/compatibility-report":
			reports.Add(1)
			var request api.CompatibilityRequest
			decoder := json.NewDecoder(r.Body)
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&request); err != nil {
				w.WriteHeader(http.StatusUnprocessableEntity)
				return
			}
			status, body := report(request.APIType)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		case strings.HasPrefix(r.URL.Path, "/provide"):
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(conflict))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &reports
}

func writeProject(t *testing.T, url, provide string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "conf")
	writeFile(t, filepath.Join(dir, "openapi.yaml"), openapiDoc)
	writeFile(t, filepath.Join(dir, "asyncapi.yaml"), asyncapiDoc)
	cfgPath := filepath.Join(dir, "sanshain.yaml")
	writeFile(t, cfgPath, "sanshainUrl: "+url+"\nserviceName: svc\n"+provide)
	return cfgPath
}

const oneOpenAPI = "provide:\n  file: openapi.yaml\n"

// A provide refused for what it breaks still fails with the refusal, and the
// report follows on stderr.
func TestProvide_RefusedForABreakPrintsTheReport(t *testing.T) {
	srv, reports := reportServer(t,
		`{"error":"version 1.1.0 breaks without a new major","proposed_version":"2.0.0","rule":"breaking_without_major"}`,
		func(string) (int, string) { return http.StatusOK, refusedReport })
	cfgPath := writeProject(t, srv.URL, oneOpenAPI)
	stdout, stderr, code := runMain(t, nil, "--config", cfgPath, "provide")
	if code != 1 {
		t.Fatalf("expected the refused provide to fail, got %d: %s", code, stdout)
	}
	if reports.Load() != 1 {
		t.Errorf("expected one report request, got %d", reports.Load())
	}
	want := "Compatibility of svc 1.1.0 (openapi, snapshot) from " + filepath.Join(filepath.Dir(cfgPath), "openapi.yaml") + ": refused (breaking_without_major)\n" +
		"Compared with 1.0.0 (ga), impact major\n" +
		"A field was removed, which needs a new major.\n" +
		"  response_field_removed GET /v1/orders 200: id is gone\n" +
		"Keep GET /v1/orders as the GA has it.\npaths:\n  /v2/orders:\n    get: {}\n"
	if !strings.HasSuffix(stderr, want) {
		t.Errorf("expected the report on stderr, got %q", stderr)
	}
	if !strings.Contains(stdout, "Error: version 1.1.0 breaks without a new major\n  Publish as 2.0.0") || strings.Contains(stdout, "Compatibility of") {
		t.Errorf("expected only the refusal on stdout, got %q", stdout)
	}
}

// The report follows the error lines, under best effort the warning's.
func TestWriteFailure_ReportFollowsTheError(t *testing.T) {
	var out strings.Builder
	err := &reportedError{err: errors.New("refused\n  Publish as 2.0.0"), report: "Compatibility of svc\n"}
	writeFailure(&out, &out, "Warning: ", err)
	if out.String() != "Warning: refused\n  Publish as 2.0.0\nCompatibility of svc\n" {
		t.Errorf("unexpected %q", out.String())
	}
	out.Reset()
	writeFailure(&out, &out, "Error: ", errors.New("plain"))
	if out.String() != "Error: plain\n" {
		t.Errorf("unexpected %q", out.String())
	}
}

// Only the two rules about what breaks fetch the report; a 409 without a rule
// (a service before 2.22.0) makes no extra call.
func TestProvide_OtherRefusalsFetchNoReport(t *testing.T) {
	for _, conflict := range []string{
		`{"error":"a GA exists","rule":"snapshot_on_ga"}`,
		`{"error":"owned by another","rule":"snapshot_owned"}`,
		`{"error":"version 1.1.0 breaks","proposed_version":"2.0.0"}`,
	} {
		srv, reports := reportServer(t, conflict, func(string) (int, string) { return http.StatusOK, refusedReport })
		stdout, _, code := runMain(t, nil, "--config", writeProject(t, srv.URL, oneOpenAPI), "provide")
		if code != 1 || reports.Load() != 0 || strings.Contains(stdout, "Compatibility of") {
			t.Errorf("%s: expected exit 1 and no report, got %d, %d reports: %s", conflict, code, reports.Load(), stdout)
		}
	}
}

// A report that cannot be had is one warning line on stderr; the refusal stays
// the error.
func TestProvide_ReportFailureIsAWarning(t *testing.T) {
	conflict := `{"error":"version 1.0.0 is GA and immutable","proposed_version":"1.0.1","rule":"immutable_ga"}`
	srv, _ := reportServer(t, conflict, func(string) (int, string) { return http.StatusNotFound, "" })
	stdout, stderr, code := runMain(t, nil, "--config", writeProject(t, srv.URL, oneOpenAPI), "provide")
	if code != 1 || !strings.HasSuffix(stderr, "⚠ Sanshain "+srv.URL+" has no compatibility report (needs 2.22.0)\n") {
		t.Errorf("expected the 404 line and exit 1, got %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "Error: version 1.0.0 is GA and immutable\n  Publish as 1.0.1") {
		t.Errorf("expected the refusal unchanged, got %s", stdout)
	}

	srv, _ = reportServer(t, conflict, func(string) (int, string) { return http.StatusInternalServerError, `{"error":"boom"}` })
	stdout, stderr, code = runMain(t, nil, "--config", writeProject(t, srv.URL, oneOpenAPI), "provide")
	if code != 1 || !strings.HasSuffix(stderr, "⚠ No compatibility report: compatibility report failed with status 500: boom\n") {
		t.Errorf("expected the failed report as a warning, got %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "Error: version 1.0.0 is GA and immutable\n  Publish as 1.0.1") {
		t.Errorf("expected the refusal unchanged, got %s", stdout)
	}
}

const twoSpecs = "provides:\n  - file: openapi.yaml\n  - file: asyncapi.yaml\n    apiType: asyncapi\n  - apiType: proto\n    retired: true\n"

// The command reports every spec, then fails when one would be refused; best
// effort turns that into a warning.
func TestCompatibility_ReportsEverySpecThenFails(t *testing.T) {
	srv, reports := reportServer(t, "", func(apiType string) (int, string) {
		if apiType == "openapi" {
			return http.StatusOK, refusedReport
		}
		return http.StatusOK, acceptedReport
	})
	cfgPath := writeProject(t, srv.URL, twoSpecs)

	stdout, _, code := runMain(t, nil, "--config", cfgPath, "compatibility")
	if code != 1 || reports.Load() != 2 {
		t.Fatalf("expected exit 1 after two reports, got %d, %d: %s", code, reports.Load(), stdout)
	}
	if !strings.Contains(stdout, "Compatibility of svc 1.0.1 (asyncapi, snapshot) from "+filepath.Join(filepath.Dir(cfgPath), "asyncapi.yaml")+": accepted\nNo GA to compare with.\n") {
		t.Errorf("expected the accepted spec reported, got %s", stdout)
	}
	if !strings.Contains(stdout, "Error: a provide would be refused for "+filepath.Join(filepath.Dir(cfgPath), "openapi.yaml")) {
		t.Errorf("expected the refused spec named, got %s", stdout)
	}

	stdout, _, code = runMain(t, nil, "--config", cfgPath, "--best-effort", "compatibility")
	if code != 0 || !strings.Contains(stdout, "Warning: a provide would be refused") {
		t.Errorf("expected a warning and exit 0 under best effort, got %d: %s", code, stdout)
	}
}

// The command sends the provide's stability.
func TestCompatibility_SendsTheProvidesStability(t *testing.T) {
	var stability atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request api.CompatibilityRequest
		_ = json.NewDecoder(r.Body).Decode(&request)
		stability.Store(request.Stability)
		_, _ = w.Write([]byte(acceptedReport))
	}))
	t.Cleanup(srv.Close)
	cfgPath := writeProject(t, srv.URL, oneOpenAPI)

	if _, _, code := runMain(t, nil, "--config", cfgPath, "--ga", "compatibility"); code != 0 || stability.Load() != "ga" {
		t.Errorf("expected ga and exit 0, got %v, %d", stability.Load(), code)
	}
	if _, _, code := runMain(t, nil, "--config", cfgPath, "compatibility"); code != 0 || stability.Load() != "snapshot" {
		t.Errorf("expected snapshot and exit 0, got %v, %d", stability.Load(), code)
	}
}

// An older service gets one warning line, and the command goes on with exit 0.
func TestCompatibility_OlderServiceWarnsOnce(t *testing.T) {
	srv, reports := reportServer(t, "", func(string) (int, string) { return http.StatusNotFound, "" })
	stdout, _, code := runMain(t, nil, "--config", writeProject(t, srv.URL, twoSpecs), "compatibility")
	if code != 0 || reports.Load() != 1 || strings.Count(stdout, "has no compatibility report (needs 2.22.0)") != 1 {
		t.Errorf("expected one warning and exit 0, got %d, %d reports: %s", code, reports.Load(), stdout)
	}
}

// In-process: a failed call fails the command, or warns under best effort and
// goes on; nothing to report on is a warning, or an error when strict.
func TestHandleCompatibility_FailuresAndNothingToReport(t *testing.T) {
	srv, reports := reportServer(t, "", func(string) (int, string) { return http.StatusBadRequest, `{"error":"unreadable"}` })
	cfg, err := config.LoadConfig(writeProject(t, srv.URL, twoSpecs), io.Discard, false)
	if err != nil {
		t.Fatal(err)
	}
	client := api.NewSanshainClient(srv.URL, "", false)

	if err := handleCompatibility(client, cfg, "snapshot"); err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Errorf("expected the 400, got %v", err)
	}
	cfg.BestEffort = true
	reports.Store(0)
	if err := handleCompatibility(client, cfg, "snapshot"); err != nil || reports.Load() != 2 {
		t.Errorf("expected both specs tried under best effort, got %v, %d", err, reports.Load())
	}

	cfg.Provide, cfg.Provides = nil, nil
	if err := handleCompatibility(client, cfg, "snapshot"); err != nil {
		t.Errorf("expected nothing to report on to be a warning, got %v", err)
	}
	cfg.Strict = true
	if err := handleCompatibility(client, cfg, "snapshot"); err == nil {
		t.Error("expected nothing to report on to fail when strict")
	}
	cfg.ServiceName = ""
	if err := handleCompatibility(client, cfg, "snapshot"); err == nil {
		t.Error("expected a missing serviceName to fail when strict")
	}
	cfg.Strict = false
	if err := handleCompatibility(client, cfg, "snapshot"); err != nil {
		t.Errorf("expected a missing serviceName to be a warning, got %v", err)
	}
}

// In-process: the report of a refused provide and of an accepted spec.
func TestHandleCompatibility_InProcess(t *testing.T) {
	srv, _ := reportServer(t, "", func(apiType string) (int, string) {
		if apiType == "openapi" {
			return http.StatusOK, refusedReport
		}
		return http.StatusOK, acceptedReport
	})
	cfg, err := config.LoadConfig(writeProject(t, srv.URL, twoSpecs), io.Discard, false)
	if err != nil {
		t.Fatal(err)
	}
	client := api.NewSanshainClient(srv.URL, "", false)
	if err := handleCompatibility(client, cfg, "snapshot"); err == nil {
		t.Error("expected the refused spec to fail the command")
	}
	if got := reportAfterConflict(client, api.CompatibilityRequest{ProducerName: "svc", Content: openapiDoc}, "openapi.yaml", false); !strings.HasPrefix(got, "Compatibility of svc 1.1.0 (openapi, snapshot) from openapi.yaml: refused (breaking_without_major)\nCompared with 1.0.0 (ga), impact major\n") {
		t.Errorf("expected the rendered report, got %q", got)
	}

	missing := api.NewSanshainClient("http://127.0.0.1:1", "", false)
	if got := reportAfterConflict(missing, api.CompatibilityRequest{ProducerName: "svc"}, "openapi.yaml", false); !strings.HasPrefix(got, "⚠ No compatibility report: ") {
		t.Errorf("expected the warning line, got %q", got)
	}
	cfg.Provide = &config.ProvideConfig{File: filepath.Join(t.TempDir(), "absent.yaml")}
	cfg.Provides = nil
	if err := handleCompatibility(client, cfg, "snapshot"); err == nil || !strings.Contains(err.Error(), "failed to read") {
		t.Errorf("expected the unreadable file named, got %v", err)
	}
}

// The header leaves out an absent rule and an absent impact.
func TestPrintReport_HeaderWithoutRuleOrImpact(t *testing.T) {
	var out strings.Builder
	printReport(&out, &api.CompatibilityReport{
		ProducerName: "svc", Version: "2.0.0", APIType: "proto", Stability: "ga",
		Baseline: &api.CompatibilityBaseline{Version: "1.4.0", Stability: "ga"},
	}, "api.proto")
	if out.String() != "Compatibility of svc 2.0.0 (proto, ga) from api.proto: refused\nCompared with 1.4.0 (ga)\n" {
		t.Errorf("unexpected %q", out.String())
	}
}

// A warning sent with the report does not turn a softened refusal into a
// strict failure; it is printed with the report.
func TestProvide_ReportWarningDoesNotFailStrict(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/compatibility-report":
			w.Header().Set("Sanshain-Warning", "report warning")
			_, _ = w.Write([]byte(refusedReport))
		default:
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"breaks","rule":"breaking_without_major"}`))
		}
	}))
	t.Cleanup(srv.Close)
	cfgPath := writeProject(t, srv.URL, "strict: true\n"+oneOpenAPI)
	stdout, stderr, code := runMain(t, nil, "--config", cfgPath, "--best-effort", "provide")
	if code != 0 || !strings.Contains(stdout, "Warning: breaks") {
		t.Errorf("expected the softened refusal and exit 0, got %d: %s", code, stdout)
	}
	if !strings.HasSuffix(stderr, "⚠ report warning\n") {
		t.Errorf("expected the report's warning after the report, got %q", stderr)
	}
}
