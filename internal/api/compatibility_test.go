package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const reportBody = `{"producername":"orders","api_type":"openapi","version":"1.1.0","stability":"snapshot","accepted":false,` +
	`"rule":"breaking_without_major","message":"breaks without a new major","proposed_version":"2.0.0",` +
	`"baseline":{"version":"1.0.0","stability":"ga"},"impact":"major","explanation":"A field was removed.",` +
	`"breaks":[{"kind":"response_field_removed","location":"GET /v1/orders 200","message":"id removed","operation":{"method":"GET","path":"/v1/orders"}}],` +
	`"proposals":[{"method":"GET","path":"/v1/orders","new_path":"/v2/orders","text":"Keep /v1/orders.","yaml":"paths:\n  /v2/orders: {}\n"}]}`

// The request carries exactly the four fields of the contract, with the
// report's name of the apiType; the answer is read whole.
func TestCompatibilityReport_SendsTheContractAndReadsTheAnswer(t *testing.T) {
	var request CompatibilityRequest
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/compatibility-report" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Errorf("expected the token, got %q", r.Header.Get("Authorization"))
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			t.Errorf("expected the contract's fields only: %v", err)
		}
		_, _ = w.Write([]byte(reportBody))
	}))
	defer ts.Close()

	client := NewSanshainClient(ts.URL, "token", false)
	report, err := client.CompatibilityReport(CompatibilityRequest{ProducerName: "orders", APIType: "grpc", Content: "c", Stability: "ga"}, false)
	if err != nil {
		t.Fatalf("expected a report, got %v", err)
	}
	if request != (CompatibilityRequest{ProducerName: "orders", APIType: "proto", Content: "c", Stability: "ga"}) {
		t.Errorf("unexpected request %+v", request)
	}
	if report.Accepted || report.Rule != "breaking_without_major" || report.Baseline == nil || report.Baseline.Version != "1.0.0" {
		t.Errorf("unexpected report %+v", report)
	}
	if len(report.Breaks) != 1 || report.Breaks[0].Kind != "response_field_removed" {
		t.Errorf("unexpected breaks %+v", report.Breaks)
	}
	if len(report.Proposals) != 1 || report.Proposals[0].YAML != "paths:\n  /v2/orders: {}\n" {
		t.Errorf("unexpected proposals %+v", report.Proposals)
	}
}

// A 404 is a service before 2.22.0; any other failure names its status.
func TestCompatibilityReport_Failures(t *testing.T) {
	status := http.StatusNotFound
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			serveVersion(w, "2.22.0")
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":"unreadable spec"}`))
	}))
	defer ts.Close()
	client := NewSanshainClient(ts.URL, "", false)

	if _, err := client.CompatibilityReport(CompatibilityRequest{ProducerName: "p", Content: "c"}, false); !errors.Is(err, ErrNoCompatibilityReport) {
		t.Errorf("expected ErrNoCompatibilityReport, got %v", err)
	}
	status = http.StatusBadRequest
	_, err := client.CompatibilityReport(CompatibilityRequest{ProducerName: "p", Content: "c"}, false)
	if err == nil || !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "unreadable spec") {
		t.Errorf("expected the 400 named, got %v", err)
	}
}

// A compressed request is gzip, like every other call.
func TestCompatibilityReport_Compressed(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Encoding") != "gzip" {
			t.Errorf("expected gzip, got %q", r.Header.Get("Content-Encoding"))
		}
		_, _ = w.Write([]byte(`{"accepted":true,"baseline":null,"explanation":"x","breaks":[]}`))
	}))
	defer ts.Close()
	report, err := NewSanshainClient(ts.URL, "", false).CompatibilityReport(CompatibilityRequest{ProducerName: "p", Content: "c"}, true)
	if err != nil || !report.Accepted || report.Baseline != nil {
		t.Errorf("unexpected %+v, %v", report, err)
	}
}

func TestCompatibilityReport_UnreachableAndUnreadable(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>"))
	}))
	client := NewSanshainClient(ts.URL, "", false)
	if _, err := client.CompatibilityReport(CompatibilityRequest{}, false); err == nil {
		t.Error("expected an error for a body that is not JSON")
	}
	ts.Close()
	if _, err := client.CompatibilityReport(CompatibilityRequest{}, false); err == nil {
		t.Error("expected an error for a closed server")
	}
}

func TestReportsCompatibility(t *testing.T) {
	for rule, want := range map[string]bool{
		"breaking_without_major": true, "immutable_ga": true,
		"snapshot_on_ga": false, "snapshot_owned": false, "": false,
	} {
		if got := ReportsCompatibility(rule); got != want {
			t.Errorf("rule %q: expected %v, got %v", rule, want, got)
		}
	}
}

func TestReportAPIType(t *testing.T) {
	for in, want := range map[string]string{"": "openapi", "openapi": "openapi", "asyncapi": "asyncapi", "proto": "proto", "grpc": "proto"} {
		if got := ReportAPIType(in); got != want {
			t.Errorf("%q: expected %q, got %q", in, want, got)
		}
	}
}

// The 409 of service 2.22.0 names its rule; an older one has none.
func TestProvide_ConflictCarriesTheRule(t *testing.T) {
	body := `{"error":"breaks","proposed_version":"2.0.0","rule":"breaking_without_major"}`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			serveVersion(w, "2.22.0")
			return
		}
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(body))
	}))
	defer ts.Close()
	client := NewSanshainClient(ts.URL, "", false)

	_, err := client.Provide(ProvidePayload{ProducerName: "p", OpenAPIYaml: "x"}, false)
	var conflict *ConflictError
	if !errors.As(err, &conflict) || conflict.Rule != "breaking_without_major" {
		t.Fatalf("expected the rule, got %v", err)
	}
	body = `{"error":"breaks","proposed_version":"2.0.0"}`
	_, err = client.Provide(ProvidePayload{ProducerName: "p", OpenAPIYaml: "x"}, false)
	if !errors.As(err, &conflict) || conflict.Rule != "" {
		t.Fatalf("expected no rule, got %v", err)
	}
}
