package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// CompatibilityRequest is the body of POST /compatibility-report (Sanshain
// Service 2.22.0). The service refuses any other field with 422, so nothing of
// a provide's stream, origin or annotations goes along.
type CompatibilityRequest struct {
	ProducerName string `json:"producername"`
	APIType      string `json:"api_type"`
	Content      string `json:"content"`
	Stability    string `json:"stability"`
}

// CompatibilityReport is the service's answer: the provide's version rules run
// as a dry run, and every change that breaks a Consumer of the GA compared with.
type CompatibilityReport struct {
	ProducerName    string                  `json:"producername"`
	APIType         string                  `json:"api_type"`
	Version         string                  `json:"version"`
	Stability       string                  `json:"stability"`
	Accepted        bool                    `json:"accepted"`
	Rule            string                  `json:"rule"`
	Message         string                  `json:"message"`
	ProposedVersion string                  `json:"proposed_version"`
	Baseline        *CompatibilityBaseline  `json:"baseline"`
	Impact          string                  `json:"impact"`
	Explanation     string                  `json:"explanation"`
	Breaks          []CompatibilityBreak    `json:"breaks"`
	Proposals       []CompatibilityProposal `json:"proposals"`
}

// CompatibilityBaseline is the GA a report compares the document with.
type CompatibilityBaseline struct {
	Version   string `json:"version"`
	Stability string `json:"stability"`
}

// CompatibilityBreak is one change that breaks a Consumer of the baseline.
type CompatibilityBreak struct {
	Kind     string `json:"kind"`
	Location string `json:"location"`
	Message  string `json:"message"`
}

// CompatibilityProposal says for one broken OpenAPI operation how to keep it:
// Text explains it, YAML is the snippet to copy into the document.
type CompatibilityProposal struct {
	Method  string `json:"method"`
	Path    string `json:"path"`
	NewPath string `json:"new_path"`
	Text    string `json:"text"`
	YAML    string `json:"yaml"`
}

// ErrNoCompatibilityReport is a service before 2.22.0, which answers 404.
var ErrNoCompatibilityReport = errors.New("the service has no compatibility report (needs 2.22.0)")

// ReportsCompatibility tells whether a provide refused with rule has a
// compatibility report worth printing: a change that breaks without a new
// major, or a changed GA. The other rules are about stability and ownership.
func ReportsCompatibility(rule string) bool {
	return rule == "breaking_without_major" || rule == "immutable_ga"
}

// ReportAPIType is the report's name for an apiType of sanshain.yaml: the
// service knows openapi, asyncapi and proto only.
func ReportAPIType(apiType string) string {
	switch apiType {
	case "":
		return "openapi"
	case "grpc":
		return "proto"
	}
	return apiType
}

// CompatibilityReport asks the service which changes of the document break,
// without providing it. It records nothing, so a read-only token may ask.
func (c *SanshainClient) CompatibilityReport(request CompatibilityRequest, compression bool) (*CompatibilityReport, error) {
	request.APIType = ReportAPIType(request.APIType)
	resp, err := c.send(http.MethodPost, "/compatibility-report", request, compression, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := c.readBody(resp)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNoCompatibilityReport
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if err := c.preTwoServerError(); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("compatibility report failed with status %d: %s", resp.StatusCode, parseErrorBody(body).Error)
	}
	return decodeCompatibilityReport(body)
}

// decodeCompatibilityReport reads the body of a successful report.
func decodeCompatibilityReport(body string) (*CompatibilityReport, error) {
	var report CompatibilityReport
	if err := json.Unmarshal([]byte(body), &report); err != nil {
		return nil, err
	}
	return &report, nil
}
