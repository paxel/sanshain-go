package api

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// serveVersion answers GET /version like a Sanshain 2.0 instance, so the
// lazy wrong-server diagnosis keeps the original error.
func serveVersion(w http.ResponseWriter, instanceVersion string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"version":"` + instanceVersion + `","instance_id":"test"}`))
}

func TestSanshainClient_Provide_SendsStabilityAndNoBranchEraFields(t *testing.T) {
	var rawBody map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/provide" {
			t.Errorf("expected /provide, got %s", r.URL.Path)
		}
		if r.Method != "POST" {
			t.Errorf("expected POST, got %s", r.Method)
		}
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &rawBody); err != nil {
			t.Fatalf("failed to decode provide body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"version":"1.4.0","stability":"snapshot","content_hash":"sha256:abc","changes":{"inserts":1,"updates":0,"deletes":0}}`))
	}))
	defer ts.Close()

	client := NewSanshainClient(ts.URL, "token", false)
	payload := ProvidePayload{
		ProducerName: "test",
		OpenAPIYaml:  "openapi: 3.0.3",
		Stability:    "snapshot",
	}
	resp, err := client.Provide(payload, false)
	if err != nil {
		t.Fatalf("Provide failed: %v", err)
	}
	if resp.Version != "1.4.0" {
		t.Errorf("expected version 1.4.0, got %s", resp.Version)
	}
	if resp.Stability != "snapshot" {
		t.Errorf("expected stability snapshot, got %s", resp.Stability)
	}

	if rawBody["producername"] != "test" {
		t.Errorf("expected producername test, got %v", rawBody["producername"])
	}
	if rawBody["stability"] != "snapshot" {
		t.Errorf("expected stability snapshot in payload, got %v", rawBody["stability"])
	}
	for _, forbidden := range []string{"branch", "base_version", "force", "timeout", "servicename"} {
		if _, present := rawBody[forbidden]; present {
			t.Errorf("branch-era field %q must not be sent, payload: %v", forbidden, rawBody)
		}
	}
}

func TestSanshainClient_Provide_GaStability(t *testing.T) {
	var rawBody map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &rawBody)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"version":"2.0.0","stability":"ga","content_hash":"sha256:abc","changes":{"inserts":0,"updates":0,"deletes":0}}`))
	}))
	defer ts.Close()

	client := NewSanshainClient(ts.URL, "token", false)
	_, err := client.Provide(ProvidePayload{ProducerName: "test", OpenAPIYaml: "x", Stability: "ga"}, false)
	if err != nil {
		t.Fatalf("Provide failed: %v", err)
	}
	if rawBody["stability"] != "ga" {
		t.Errorf("expected stability ga in payload, got %v", rawBody["stability"])
	}
}

func TestSanshainClient_Provide_ConflictSurfacesProposedVersion(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			serveVersion(w, "2.0.0")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"version 1.2.0 is GA and immutable","proposed_version":"1.3.0"}`))
	}))
	defer ts.Close()

	client := NewSanshainClient(ts.URL, "token", false)
	_, err := client.Provide(ProvidePayload{ProducerName: "test", OpenAPIYaml: "x", Stability: "ga"}, false)
	if err == nil {
		t.Fatal("expected 409 error")
	}

	var conflict *ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("expected ConflictError, got %T: %v", err, err)
	}
	if conflict.ProposedVersion != "1.3.0" {
		t.Errorf("expected proposed version 1.3.0, got %q", conflict.ProposedVersion)
	}
	if conflict.Message != "version 1.2.0 is GA and immutable" {
		t.Errorf("expected server message surfaced, got %q", conflict.Message)
	}
	if !strings.Contains(err.Error(), "1.3.0") {
		t.Errorf("expected error text to surface proposed version, got %q", err.Error())
	}
}

func TestSanshainClient_Require_SendsVersionAndNoBranchEraParams(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/require" {
			t.Errorf("expected /require, got %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("consumername") != "client" {
			t.Errorf("expected consumername client, got %s", q.Get("consumername"))
		}
		if q.Get("producername") != "service" {
			t.Errorf("expected producername service, got %s", q.Get("producername"))
		}
		if q.Get("version") != "1.2.0" {
			t.Errorf("expected version 1.2.0, got %s", q.Get("version"))
		}
		for _, forbidden := range []string{"branch", "timeout", "pull_from_branch", "source_protected_branch", "clientname", "servicename"} {
			if q.Has(forbidden) {
				t.Errorf("branch-era query param %q must not be sent", forbidden)
			}
		}
		_, _ = w.Write([]byte("openapi-content"))
	}))
	defer ts.Close()

	client := NewSanshainClient(ts.URL, "token", false)
	res, err := client.Require("client", "service", "1.2.0", "/path", "GET", false, "openapi")
	if err != nil {
		t.Fatalf("Require failed: %v", err)
	}
	if res != "openapi-content" {
		t.Errorf("expected openapi-content, got %s", res)
	}
}

func TestSanshainClient_Require_NotFoundIsDistinct(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			serveVersion(w, "2.0.0")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"no version 9.9.9 for producer service"}`))
	}))
	defer ts.Close()

	client := NewSanshainClient(ts.URL, "token", false)
	_, err := client.Require("client", "service", "9.9.9", "/path", "GET", false, "openapi")
	if err == nil {
		t.Fatal("expected 404 error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "404") || !strings.Contains(msg, "service@9.9.9") {
		t.Errorf("expected distinct 404 message naming the pin, got %q", msg)
	}
	if !strings.Contains(msg, "GET /producers/service/versions") {
		t.Errorf("expected hint to list available versions, got %q", msg)
	}
}

func TestSanshainClient_Require_GoneIsDistinct(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			serveVersion(w, "2.0.0")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusGone)
		_, _ = w.Write([]byte(`{"error":"GET /gone is not part of version 1.2.0"}`))
	}))
	defer ts.Close()

	client := NewSanshainClient(ts.URL, "token", false)
	_, err := client.Require("client", "service", "1.2.0", "/gone", "GET", false, "openapi")
	if err == nil {
		t.Fatal("expected 410 error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "410") || !strings.Contains(msg, "deliberately lacks") {
		t.Errorf("expected distinct 410 message, got %q", msg)
	}
	if !strings.Contains(msg, "GET /gone is not part of version 1.2.0") {
		t.Errorf("expected server message surfaced, got %q", msg)
	}
}

func TestSanshainClient_RequireBundle_SendsVersionPayload(t *testing.T) {
	var rawBody map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/require-bundle" {
			t.Errorf("expected /require-bundle, got %s", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &rawBody); err != nil {
			t.Fatalf("failed to decode bundle body: %v", err)
		}
		_, _ = w.Write([]byte("bundle-content"))
	}))
	defer ts.Close()

	client := NewSanshainClient(ts.URL, "token", false)
	payload := RequireBundlePayload{
		ConsumerName: "client",
		ProducerName: "service",
		Version:      "1.2.0",
		Endpoints:    []RequireBundleEndpoint{{Path: "/path", Method: "GET"}},
	}
	res, err := client.RequireBundle(payload, false)
	if err != nil {
		t.Fatalf("RequireBundle failed: %v", err)
	}
	if res != "bundle-content" {
		t.Errorf("expected bundle-content, got %s", res)
	}

	if rawBody["consumername"] != "client" || rawBody["producername"] != "service" {
		t.Errorf("expected consumername/producername, got %v", rawBody)
	}
	if rawBody["version"] != "1.2.0" {
		t.Errorf("expected version 1.2.0 in payload, got %v", rawBody["version"])
	}
	for _, forbidden := range []string{"branch", "timeout", "clientname", "servicename"} {
		if _, present := rawBody[forbidden]; present {
			t.Errorf("branch-era field %q must not be sent, payload: %v", forbidden, rawBody)
		}
	}
}

func TestSanshainClient_LazyWrongServerDiagnosis(t *testing.T) {
	versionCalls := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			versionCalls++
			serveVersion(w, "1.7.3")
			return
		}
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`unknown field 'stability'`))
	}))
	defer ts.Close()

	client := NewSanshainClient(ts.URL, "token", false)
	_, err := client.Provide(ProvidePayload{ProducerName: "test", OpenAPIYaml: "x", Stability: "snapshot"}, false)
	if err == nil {
		t.Fatal("expected error against pre-2.0 server")
	}
	expected := "Sanshain server at " + ts.URL + " is 1.7.3; this client requires Sanshain 2.x — upgrade the server"
	if err.Error() != expected {
		t.Errorf("expected wrong-server diagnosis %q, got %q", expected, err.Error())
	}
	if versionCalls != 1 {
		t.Errorf("expected exactly one lazy GET /version, got %d", versionCalls)
	}

	// A second failure must reuse the memoized diagnosis (no second GET /version).
	_, err = client.Require("client", "service", "1.0.0", "/p", "GET", false, "openapi")
	if err == nil || err.Error() != expected {
		t.Errorf("expected memoized wrong-server diagnosis, got %v", err)
	}
	if versionCalls != 1 {
		t.Errorf("expected /version to be called once in total, got %d", versionCalls)
	}
}

func TestSanshainClient_NoDiagnosisWhenServerIs2x(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			serveVersion(w, "2.1.0")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"info.version is not strict semver"}`))
	}))
	defer ts.Close()

	client := NewSanshainClient(ts.URL, "token", false)
	_, err := client.Provide(ProvidePayload{ProducerName: "test", OpenAPIYaml: "x", Stability: "snapshot"}, false)
	if err == nil {
		t.Fatal("expected 400 error")
	}
	if strings.Contains(err.Error(), "upgrade the server") {
		t.Errorf("2.x server must keep the original error, got %q", err.Error())
	}
	if !strings.Contains(err.Error(), "status 400") {
		t.Errorf("expected original 400 error, got %q", err.Error())
	}
}

// --- 2.2: streams, retire, harvested subscriptions, line endings ---

func TestResolveStream_DefaultsAndPrecedence(t *testing.T) {
	s, warning := ResolveStream(false, "", "", "")
	if warning != "" || s.Trunk || s.Tag != "" {
		t.Fatalf("undeclared stream must be the zero value, got %+v, %q", s, warning)
	}
	s, _ = ResolveStream(false, "", "true", "")
	if !s.Trunk {
		t.Error("SANSHAIN_TRUNK=true must declare trunk")
	}
	s, _ = ResolveStream(false, "from-flag", "", "from-env")
	if s.Tag != "from-flag" {
		t.Errorf("the flag must beat the environment, got %q", s.Tag)
	}
	s, _ = ResolveStream(false, "", "", "R")
	if s.Tag != "R" {
		t.Errorf("SANSHAIN_TAG must apply when no flag is set, got %q", s.Tag)
	}
}

func TestResolveStream_TrunkEnvSwitchSpellings(t *testing.T) {
	for value, want := range map[string]bool{"1": true, "TRUE": true, " true ": true, "yes": false, "false": false} {
		s, warning := ResolveStream(false, "", value, "")
		if warning != "" {
			t.Fatalf("SANSHAIN_TRUNK=%q: unexpected warning %q", value, warning)
		}
		if s.Trunk != want {
			t.Errorf("SANSHAIN_TRUNK=%q: trunk = %v, want %v", value, s.Trunk, want)
		}
	}
}

// Trunk and a tag together is no error: the build is recorded in neither.
func TestResolveStream_TrunkAndTagRecordsNeither(t *testing.T) {
	want := "trunk and tag are mutually exclusive - this build is recorded in neither"
	for _, args := range [][4]string{{"true", "R", "", ""}, {"true", "", "", "R"}, {"", "R", "1", ""}} {
		s, warning := ResolveStream(args[0] == "true", args[1], args[2], args[3])
		if warning != want {
			t.Errorf("%v: expected %q, got %q", args, want, warning)
		}
		if s != (Stream{}) {
			t.Errorf("%v: neither stream may be sent, got %+v", args, s)
		}
	}
}

func TestProvide_CarriesTheDeclaredStream(t *testing.T) {
	var rawBody map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		// A fresh map per request: Unmarshal into a reused map merges keys,
		// which would let a previous request's stream leak into this one.
		rawBody = map[string]any{}
		_ = json.Unmarshal(body, &rawBody)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"version":"1.0.0","stability":"snapshot","content_hash":"sha256:a","changes":{"inserts":0,"updates":0,"deletes":0}}`))
	}))
	defer ts.Close()
	client := NewSanshainClient(ts.URL, "", false)

	_, err := client.Provide(ProvidePayload{ProducerName: "p", OpenAPIYaml: "x", Stability: "snapshot", Trunk: true}, false)
	if err != nil {
		t.Fatalf("Provide failed: %v", err)
	}
	if rawBody["trunk"] != true {
		t.Errorf("trunk must ride the payload, got %v", rawBody)
	}

	_, _ = client.Provide(ProvidePayload{ProducerName: "p", OpenAPIYaml: "x", Stability: "snapshot", Tag: "R"}, false)
	if rawBody["tag"] != "R" {
		t.Errorf("tag must ride the payload, got %v", rawBody)
	}

	// Undeclared: both fields absent, not false/empty.
	_, _ = client.Provide(ProvidePayload{ProducerName: "p", OpenAPIYaml: "x", Stability: "snapshot"}, false)
	if _, present := rawBody["trunk"]; present {
		t.Error("an undeclared stream must omit trunk entirely")
	}
	if _, present := rawBody["tag"]; present {
		t.Error("an undeclared stream must omit tag entirely")
	}
}

func TestRequireWithEtag_StreamRidesTheQuery(t *testing.T) {
	var gotQuery map[string][]string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		_, _ = w.Write([]byte("paths: {}"))
	}))
	defer ts.Close()
	client := NewSanshainClient(ts.URL, "", false)

	_, err := client.RequireWithEtag("c", "p", "1.0.0", "/x", "GET", false, "", "", Stream{Trunk: true}, "", nil)
	if err != nil {
		t.Fatalf("require failed: %v", err)
	}
	if got := gotQuery["trunk"]; len(got) != 1 || got[0] != "true" {
		t.Errorf("trunk must ride the query on the single require, got %v", gotQuery)
	}

	_, _ = client.RequireWithEtag("c", "p", "1.0.0", "/x", "GET", false, "", "", Stream{Tag: "R"}, "", nil)
	if got := gotQuery["tag"]; len(got) != 1 || got[0] != "R" {
		t.Errorf("tag must ride the query, got %v", gotQuery)
	}

	_, _ = client.RequireWithEtag("c", "p", "1.0.0", "/x", "GET", false, "", "", Stream{}, "", nil)
	if _, present := gotQuery["trunk"]; present {
		t.Error("an undeclared stream must not send trunk")
	}
}

// The bundle endpoint reads the stream from the body — the server's handler
// has no query extractor, so query parameters would be silently dropped and a
// trunk build would record no trunk pins.
func TestRequireBundle_StreamRidesTheBody(t *testing.T) {
	var rawBody map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &rawBody)
		_, _ = w.Write([]byte("paths: {}"))
	}))
	defer ts.Close()
	client := NewSanshainClient(ts.URL, "", false)

	payload := RequireBundlePayload{
		ConsumerName: "c", ProducerName: "p", Version: "1.0.0",
		Endpoints: []RequireBundleEndpoint{{Path: "/x", Method: "GET"}, {Path: "/y", Method: "GET"}},
		Trunk:     true,
	}
	if _, err := client.RequireBundle(payload, false); err != nil {
		t.Fatalf("bundle failed: %v", err)
	}
	if rawBody["trunk"] != true {
		t.Errorf("trunk must ride the bundle body, got %v", rawBody)
	}
}

func TestRetire_SendsRetiredWithNoDocument(t *testing.T) {
	var rawBody map[string]any
	var gotPath string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &rawBody)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"tag_cleared":"messaging","trunk_pins_closed":2,"contracts_released":1}`))
	}))
	defer ts.Close()
	client := NewSanshainClient(ts.URL, "", false)

	shed, err := client.Retire("notifier", "asyncapi", false)
	if err != nil {
		t.Fatalf("Retire failed: %v", err)
	}
	if gotPath != "/provide/asyncapi" {
		t.Errorf("a retire is the family's own provide call, got %s", gotPath)
	}
	if rawBody["retired"] != true || rawBody["producername"] != "notifier" {
		t.Errorf("unexpected retire payload: %v", rawBody)
	}
	for _, forbidden := range []string{"asyncapi_yaml", "openapi_yaml", "stability", "trunk", "tag"} {
		if _, present := rawBody[forbidden]; present {
			t.Errorf("a retire must not carry %q, payload: %v", forbidden, rawBody)
		}
	}
	if shed.TagCleared != "messaging" || shed.TrunkPinsClosed != 2 || shed.ContractsReleased != 1 {
		t.Errorf("unexpected retire result: %+v", shed)
	}
}

func TestRetire_ForbiddenNamesBothWaysIn(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			serveVersion(w, "2.2.0")
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"retiring an API family of 'svc' requires the 'releaser' role"}`))
	}))
	defer ts.Close()
	client := NewSanshainClient(ts.URL, "", false)

	_, err := client.Retire("svc", "openapi", false)
	if err == nil {
		t.Fatal("expected a refusal")
	}
	if !strings.Contains(err.Error(), "releaser") || !strings.Contains(err.Error(), "maintainer") {
		t.Errorf("the refusal names both ways in, got: %v", err)
	}
}

// The remedy for a GA 403 is a role grant — nothing the Producer can change in
// its own repository — so the message has to name it.
func TestProvide_ForbiddenNamesTheReleaserRole(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			serveVersion(w, "2.2.0")
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"publishing GA for 'svc' requires the 'releaser' role"}`))
	}))
	defer ts.Close()
	client := NewSanshainClient(ts.URL, "", false)

	_, err := client.Provide(ProvidePayload{ProducerName: "svc", OpenAPIYaml: "x", Stability: "ga"}, false)
	if err == nil {
		t.Fatal("expected a refusal")
	}
	if !strings.Contains(err.Error(), "releaser") || !strings.Contains(err.Error(), "snapshot") ||
		!strings.Contains(err.Error(), "autoGa off") || !strings.Contains(err.Error(), "SANSHAIN_GA=false") {
		t.Errorf("the refusal names the role and the fallback, got: %v", err)
	}
}

const readOnlyRefusal = "this API token has scope 'read_only' and may not change the catalog; create a token with scope 'full' for provide, require and catalog pushes"

// Only the releaser refusal gets the releaser hint; any other 403, a
// read-only token's among them, shows the service's message alone.
func TestForbidden_WithoutTheReleaserReasonShowsTheServiceMessageOnly(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			serveVersion(w, "2.13.0")
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"` + readOnlyRefusal + `"}`))
	}))
	defer ts.Close()
	client := NewSanshainClient(ts.URL, "", false)

	_, err := client.Provide(ProvidePayload{ProducerName: "svc", OpenAPIYaml: "x", Stability: "snapshot"}, false)
	if err == nil || err.Error() != "provide refused (403): "+readOnlyRefusal {
		t.Errorf("expected the service's message alone, got: %v", err)
	}
	_, err = client.Retire("svc", "openapi", false)
	if err == nil || err.Error() != "retire refused (403): "+readOnlyRefusal {
		t.Errorf("expected the service's message alone, got: %v", err)
	}
}

func TestHarvestedSubscriptions_ParseAndClassify(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"version":"1.0.0","stability":"snapshot","content_hash":"sha256:a",
			"changes":{"inserts":0,"updates":0,"deletes":0},
			"harvested_subscriptions":[
			  {"channel":"user/signup","message_name":"UserSignedUp","owner":"accounts"},
			  {"channel":"order/placed","message_name":"OrderPlaced","drift":"expects 'total'"}]}`))
	}))
	defer ts.Close()
	client := NewSanshainClient(ts.URL, "", false)

	resp, err := client.ProvideAsyncAPI(ProvideAsyncAPIPayload{ProducerName: "p", AsyncAPIYaml: "x", Stability: "snapshot"}, false)
	if err != nil {
		t.Fatalf("provide failed: %v", err)
	}
	if len(resp.HarvestedSubscriptions) != 2 {
		t.Fatalf("expected 2 harvested subscriptions, got %d", len(resp.HarvestedSubscriptions))
	}
	resolved, drifting := resp.HarvestedSubscriptions[0], resp.HarvestedSubscriptions[1]
	if resolved.Advisory() {
		t.Error("a resolved subscription is not an advisory")
	}
	if !strings.Contains(resolved.Describe(), "accounts") {
		t.Errorf("the line names the owner, got %q", resolved.Describe())
	}
	if !drifting.Advisory() {
		t.Error("drift is an advisory")
	}
	if !strings.Contains(drifting.Describe(), "no publisher yet") || !strings.Contains(drifting.Describe(), "total") {
		t.Errorf("the line names the gap and the drift, got %q", drifting.Describe())
	}
}

// Byte-for-byte comparison server-side: a CRLF checkout must hash the same as
// an LF one, or the same commit conflicts with itself depending on the runner.
func TestNormalizeLineEndings(t *testing.T) {
	if got := NormalizeLineEndings("a\r\nb\rc\n"); got != "a\nb\nc\n" {
		t.Errorf("expected LF-only, got %q", got)
	}
	lf := "a\nb\n"
	if got := NormalizeLineEndings(lf); got != lf {
		t.Errorf("LF content must pass through unchanged, got %q", got)
	}
}

func TestPushCatalog_PutsCompressedPayload(t *testing.T) {
	var method, path, encoding, auth string
	var body map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.EscapedPath()
		encoding, auth = r.Header.Get("Content-Encoding"), r.Header.Get("Authorization")
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Fatalf("expected a gzip body: %v", err)
		}
		raw, _ := io.ReadAll(zr)
		_ = json.Unmarshal(raw, &body)
		_, _ = w.Write([]byte(`{"system":"a/b","trunk":false,"resources":["resource:default/db"]}`))
	}))
	defer ts.Close()

	client := NewSanshainClient(ts.URL, "tok", false)
	resp, err := client.PushCatalog("a/b", "kind: Component", false, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if method != http.MethodPut || path != "/catalog/a%2Fb" {
		t.Errorf("expected PUT /catalog/a%%2Fb, got %s %s", method, path)
	}
	if encoding != "gzip" || auth != "Bearer tok" {
		t.Errorf("expected gzip and bearer auth, got %q %q", encoding, auth)
	}
	if body["catalog_info_yaml"] != "kind: Component" {
		t.Errorf("unexpected body %v", body)
	}
	if _, present := body["trunk"]; present {
		t.Errorf("trunk must be omitted when false, got %v", body)
	}
	if resp.System != "a/b" || len(resp.Resources) != 1 {
		t.Errorf("unexpected response %+v", resp)
	}
}

// A 400 can only come from a service that predates the warning: it gets the
// generic error mapping.
func TestPushCatalog_400IsGenericFailure(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			_, _ = w.Write([]byte(`{"version":"2.4.0"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"no Component named 'svc'"}`))
	}))
	defer ts.Close()

	_, err := NewSanshainClient(ts.URL, "", false).PushCatalog("svc", "x", false, false, nil)
	if err == nil || !strings.Contains(err.Error(), "request failed with status 400") {
		t.Errorf("expected the generic 400 mapping, got %v", err)
	}
}

func TestPushCatalog_Recorded(t *testing.T) {
	cases := map[string]bool{
		`{"system":"s","trunk":false,"resources":[],"recorded":false}`:   false,
		`{"system":"s","trunk":false,"resources":["r"],"recorded":true}`: true,
		// An older 2.4.0 pre-release service sends no recorded field.
		`{"system":"s","trunk":false,"resources":["r"]}`: true,
	}
	for body, want := range cases {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		resp, err := NewSanshainClient(ts.URL, "", false).PushCatalog("s", "x", false, false, nil)
		ts.Close()
		if err != nil || resp.Recorded != want {
			t.Errorf("%s: expected recorded=%v, got %+v, %v", body, want, resp, err)
		}
	}
}

// warningServer answers every call with status and two Sanshain-Warning
// header lines, the first containing a comma.
func warningServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			_, _ = w.Write([]byte(`{"version":"2.4.0"}`))
			return
		}
		w.Header().Add("Sanshain-Warning", "first, with a comma")
		w.Header().Add("Sanshain-Warning", "second")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestTakeWarnings_EveryCallEveryStatus(t *testing.T) {
	calls := map[string]func(*SanshainClient){
		"provide": func(c *SanshainClient) {
			_, _ = c.Provide(ProvidePayload{ProducerName: "p", OpenAPIYaml: "x", Stability: "snapshot"}, false)
		},
		"provide asyncapi": func(c *SanshainClient) {
			_, _ = c.ProvideAsyncAPI(ProvideAsyncAPIPayload{ProducerName: "p", AsyncAPIYaml: "x", Stability: "snapshot"}, false)
		},
		"provide grpc": func(c *SanshainClient) {
			_, _ = c.ProvideProto(ProvideProtoPayload{ProducerName: "p", ProtoContent: "x", Stability: "snapshot"}, false)
		},
		"retire":  func(c *SanshainClient) { _, _ = c.Retire("p", "openapi", false) },
		"require": func(c *SanshainClient) { _, _ = c.Require("c", "p", "1.0.0", "/x", "GET", false, "") },
		"require etag": func(c *SanshainClient) {
			_, _ = c.RequireWithEtag("c", "p", "1.0.0", "/x", "GET", false, "", "\"e\"", Stream{}, "", nil)
		},
		"bundle": func(c *SanshainClient) {
			_, _ = c.RequireBundle(RequireBundlePayload{ConsumerName: "c", ProducerName: "p", Version: "1.0.0"}, false)
		},
		"catalog": func(c *SanshainClient) { _, _ = c.PushCatalog("s", "x", false, false, nil) },
	}
	for _, status := range []int{http.StatusOK, http.StatusNotModified, http.StatusBadRequest} {
		ts := warningServer(t, status, `{"system":"s","recorded":false}`)
		for name, call := range calls {
			c := NewSanshainClient(ts.URL, "", false)
			call(c)
			got := c.TakeWarnings()
			if len(got) != 2 || got[0] != "first, with a comma" || got[1] != "second" {
				t.Errorf("%s (%d): expected both header lines unsplit, got %q", name, status, got)
			}
			if again := c.TakeWarnings(); len(again) != 0 {
				t.Errorf("%s (%d): TakeWarnings must forget what it returned, got %q", name, status, again)
			}
		}
	}
}

func TestAtLeast(t *testing.T) {
	cases := map[string]bool{
		"2.4.0": true, "2.4.1": true, "2.10.0": true, "3.0.0": true, "v2.4.0": true, "2.4.0-rc1": true, "2.4": true,
		"2.3.9": false, "1.9.0": false, "": false, "unknown": false,
	}
	for v, want := range cases {
		if got := atLeast(v, 2, 4, 0); got != want {
			t.Errorf("atLeast(%q) = %v, want %v", v, got, want)
		}
	}
}

const testHash = "9ec074b7c58fcb5bf4dae1e12d285a617adf3310785b31d33ac4e0820afa35ca"

// Every require sends the client's RequiresHash: on the query of a require,
// in the body of a bundle; none when it is empty.
func TestRequire_SendsTheRequiresHash(t *testing.T) {
	rec := newRecorder(t, http.StatusBadRequest, "openapi: 3.0.3\n")
	c := NewSanshainClient(rec.URL, "", false)
	c.RequiresHash = testHash
	if _, err := c.RequireWithEtag("c", "p", "1.0.0", "/x", "GET", false, "", "", Stream{}, "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RequireBundleWithEtag(RequireBundlePayload{ConsumerName: "c", ProducerName: "p", Version: "1.0.0"}, false, ""); err != nil {
		t.Fatal(err)
	}
	if q, _ := url.ParseQuery(rec.queries[0]); q.Get("requires_hash") != testHash {
		t.Errorf("require: want the hash on the query, got %q", rec.queries[0])
	}
	if rec.bodies[1]["requires_hash"] != testHash {
		t.Errorf("bundle: want the hash in the body, got %v", rec.bodies[1])
	}

	c.RequiresHash = ""
	_, _ = c.RequireWithEtag("c", "p", "1.0.0", "/x", "GET", false, "", "", Stream{}, "", nil)
	_, _ = c.RequireBundleWithEtag(RequireBundlePayload{ConsumerName: "c", ProducerName: "p", Version: "1.0.0"}, false, "")
	if _, present := rec.bodies[3]["requires_hash"]; present || strings.Contains(rec.queries[2], "requires_hash") {
		t.Errorf("no hash, no field: %q, %v", rec.queries[2], rec.bodies[3])
	}
}

// A service before 2.18.0 refuses the hash, a require with 400 and a bundle
// with 422: the call is repeated without it and the client sends none for the
// rest of the run. One field per answer, so annotations go first.
func TestRequire_RepeatsWithoutTheHashWhenAnOldServiceRefusesIt(t *testing.T) {
	rec := newRecorder(t, http.StatusBadRequest, "openapi: 3.0.3\n", "annotations", "requires_hash")
	c := NewSanshainClient(rec.URL, "", false)
	c.RequiresHash = testHash
	result, err := c.RequireWithEtag("c", "p", "1.0.0", "/orders", "SEND", false, "asyncapi", "", Stream{}, "openapi", filledExample())
	if err != nil || result.Content != "openapi: 3.0.3\n" {
		t.Fatalf("want the repeated require to succeed, got %v, %v", result, err)
	}
	if len(rec.queries) != 3 || strings.Contains(rec.queries[2], "requires_hash") || !strings.Contains(rec.queries[2], "format=openapi") {
		t.Errorf("want two repeats, the last without hash and annotations, got %q", rec.queries)
	}
	_, _ = c.RequireWithEtag("c", "p", "1.0.0", "/x", "GET", false, "", "", Stream{}, "", nil)
	if len(rec.queries) != 4 || strings.Contains(rec.queries[3], "requires_hash") {
		t.Errorf("after a refusal the client sends no hash, got %q", rec.queries)
	}

	rec = newRecorder(t, http.StatusUnprocessableEntity, "openapi: 3.0.3\n", "requires_hash")
	c = NewSanshainClient(rec.URL, "", false)
	c.RequiresHash = testHash
	payload := RequireBundlePayload{ConsumerName: "c", ProducerName: "p", Version: "1.0.0", Trunk: true}
	if result, err := c.RequireBundleWithEtag(payload, false, ""); err != nil || result.Content != "openapi: 3.0.3\n" {
		t.Fatalf("want the repeated bundle to succeed, got %v, %v", result, err)
	}
	if _, present := rec.bodies[1]["requires_hash"]; len(rec.bodies) != 2 || present || rec.bodies[1]["trunk"] != true {
		t.Errorf("want one repeat without the hash, the rest kept, got %v", rec.bodies)
	}
	_, _ = c.RequireWithEtag("c", "p", "1.0.0", "/x", "GET", false, "", "", Stream{}, "", nil)
	if strings.Contains(rec.queries[2], "requires_hash") {
		t.Errorf("after a refusal the client sends no hash, got %q", rec.queries[2])
	}
}

// Another status naming the hash is no refusal of the field: the call fails.
func TestRequire_TheHashRefusedWithAnotherStatusFails(t *testing.T) {
	rec := newRecorder(t, http.StatusUnprocessableEntity, "openapi: 3.0.3\n", "requires_hash")
	c := NewSanshainClient(rec.URL, "", false)
	c.RequiresHash = testHash
	if _, err := c.RequireWithEtag("c", "p", "1.0.0", "/x", "GET", false, "", "", Stream{}, "", nil); err == nil || len(rec.queries) != 1 {
		t.Errorf("want the require to fail without a repeat, got %v, %q", err, rec.queries)
	}
}

func TestPushCatalogTaggedSendsTheTagAndDropsItForAnOldService(t *testing.T) {
	var bodies []map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		bodies = append(bodies, body)
		if _, tagged := body["tag"]; tagged && len(bodies) == 1 {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte("Failed to deserialize the JSON body into the target type: unknown field `tag`, expected one of `catalog_info_yaml`, `trunk`"))
			return
		}
		_, _ = w.Write([]byte(`{"system":"s","trunk":false,"resources":[],"recorded":true}`))
	}))
	defer ts.Close()

	client := NewSanshainClient(ts.URL, "", false)
	resp, err := client.PushCatalogTagged("s", "kind: Component", false, "release-7", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Recorded || len(bodies) != 2 {
		t.Fatalf("expected a retry, got %d calls", len(bodies))
	}
	if bodies[0]["tag"] != "release-7" {
		t.Errorf("first call should carry the tag: %v", bodies[0])
	}
	if _, tagged := bodies[1]["tag"]; tagged {
		t.Errorf("the retry must drop the tag: %v", bodies[1])
	}
	if len(client.TakeWarnings()) != 0 {
		t.Error("a refused tag is no strict warning")
	}
}

func TestRequireNotesTheUpgradeProposalOn200And304(t *testing.T) {
	calls := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("X-Sanshain-Upgrade", "1.5.0")
		if r.URL.Path == "/require-bundle" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = w.Write([]byte("openapi: 3.0.3\n"))
	}))
	defer ts.Close()
	client := NewSanshainClient(ts.URL, "", false)
	if _, err := client.RequireWithEtag("shop", "orders", "1.0.0", "/orders", "GET", false, "openapi", "", Stream{}, "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := client.RequireBundleWithEtag(RequireBundlePayload{ConsumerName: "shop", ProducerName: "billing", Version: "2.0.0"}, false, "e"); err != nil {
		t.Fatal(err)
	}
	upgrades := client.TakeUpgrades()
	if len(upgrades) != 2 || upgrades[0] != (UpgradeProposal{Producer: "orders", Version: "1.0.0", Upgrade: "1.5.0"}) || upgrades[1].Producer != "billing" {
		t.Fatalf("unexpected upgrades %v", upgrades)
	}
	want := "Sanshain: orders 1.0.0 -> 1.5.0 breaks none of your endpoints. Run 'sanshain-go upgrade' to move sanshain.yaml."
	if upgrades[0].Notice() != want {
		t.Errorf("notice: %q", upgrades[0].Notice())
	}
	if len(client.TakeUpgrades()) != 0 || len(client.TakeWarnings()) != 0 {
		t.Error("taken once, and no warning")
	}
}

func TestUpgradePlanAnswersAndFailures(t *testing.T) {
	status, body := http.StatusOK, `{"plan":[{"producername":"orders","version":"1.0.0","found":true,"upgrade":"1.2.0","replaced":[]}]}`
	var sent map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &sent)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer ts.Close()
	client := NewSanshainClient(ts.URL, "", false)
	plan, err := client.UpgradePlan([]PlanRequire{{ProducerName: "orders", APIType: "openapi", Version: "1.0.0", Endpoints: []PlannedEndpoint{{Method: "GET", Path: "/orders"}}}})
	if err != nil || len(plan) != 1 || plan[0].Upgrade == nil || *plan[0].Upgrade != "1.2.0" {
		t.Fatalf("plan %v %v", plan, err)
	}
	if requires, _ := sent["requires"].([]any); len(requires) != 1 {
		t.Errorf("sent %v", sent)
	}
	status, body = http.StatusNotFound, ""
	if plan, err := client.UpgradePlan(nil); plan != nil || err != nil {
		t.Errorf("404: %v %v", plan, err)
	}
	status, body = http.StatusInternalServerError, "boom"
	if _, err := client.UpgradePlan(nil); err == nil || !strings.Contains(err.Error(), "500") {
		t.Errorf("500: %v", err)
	}
	status, body = http.StatusOK, "not json"
	if _, err := client.UpgradePlan(nil); err == nil {
		t.Error("bad json must fail")
	}
	status, body = http.StatusOK, `{}`
	if plan, err := client.UpgradePlan(nil); err != nil || plan == nil || len(plan) != 0 {
		t.Errorf("empty plan: %v %v", plan, err)
	}
}
