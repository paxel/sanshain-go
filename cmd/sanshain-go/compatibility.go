package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/paxel/sanshain-go/v2/internal/api"
	"github.com/paxel/sanshain-go/v2/internal/config"
)

// noReportWarning is the one line for a service before 2.22.0, which has no
// compatibility report.
func noReportWarning(client *api.SanshainClient) string {
	return fmt.Sprintf("Sanshain %s has no compatibility report (needs 2.22.0)", client.BaseURL)
}

// reportAfterConflict renders the compatibility report of a provide that was
// refused for what it breaks. The refusal stays the build's error, and the
// report follows its lines on stderr: a report that cannot be had is a warning
// line there, never a failure of its own.
func reportAfterConflict(client *api.SanshainClient, request api.CompatibilityRequest, file string, compression bool) string {
	var out strings.Builder
	report, err := client.CompatibilityReport(request, compression)
	switch {
	case errors.Is(err, api.ErrNoCompatibilityReport):
		fmt.Fprintf(&out, "⚠ %s\n", noReportWarning(client))
	case err != nil:
		fmt.Fprintf(&out, "⚠ No compatibility report: %v\n", err)
	default:
		printReport(&out, report, file)
	}
	for _, w := range client.TakeWarnings() {
		fmt.Fprintf(&out, "⚠ %s\n", w)
	}
	return out.String()
}

// reportedError is a refused provide with the compatibility report that is
// printed after its lines.
type reportedError struct {
	err    error
	report string
}

func (e *reportedError) Error() string { return e.err.Error() }

func (e *reportedError) Unwrap() error { return e.err }

// printFailure prints a failed call after prefix ("Error: ", "Warning: "),
// then the compatibility report it carries on stderr.
func printFailure(prefix string, err error) {
	writeFailure(os.Stdout, os.Stderr, prefix, err)
}

func writeFailure(stdout, stderr io.Writer, prefix string, err error) {
	_, _ = fmt.Fprintf(stdout, "%s%v\n", prefix, err)
	var reported *reportedError
	if errors.As(err, &reported) {
		_, _ = fmt.Fprint(stderr, reported.report)
	}
}

// handleCompatibility prints the compatibility report of every spec the
// provide entries name, without providing any. It fails when one of them
// would be refused, after all of them are reported.
func handleCompatibility(client *api.SanshainClient, cfg *config.SanshainConfig, stability string) error {
	if cfg.ServiceName == "" {
		if cfg.Strict {
			return &configError{"serviceName is required (in sanshain.yaml or via environment)"}
		}
		fmt.Println("⚠ No serviceName configured. Skipping compatibility. Set strict: true to fail in this case.")
		return nil
	}

	var refused []string
	reported := false
	for _, p := range provideEntries(cfg) {
		if p.Retired {
			continue
		}
		for _, f := range specFiles(p) {
			reported = true
			report, err := reportFile(client, cfg, f, stability)
			if errors.Is(err, api.ErrNoCompatibilityReport) {
				printWarning(noReportWarning(client))
				return nil
			}
			if err := soften(cfg.BestEffort, checkWarnings(cfg.Strict, client.TakeWarnings(), err)); err != nil {
				return err
			}
			if report == nil {
				continue
			}
			printReport(os.Stdout, report, f.path)
			if !report.Accepted {
				refused = append(refused, f.path)
			}
		}
	}

	if !reported {
		if cfg.Strict {
			return &configError{"no specification files found to report on"}
		}
		fmt.Println("⚠ No specification files found to report on. Skipping. Set strict: true to fail in this case.")
		return nil
	}
	if len(refused) > 0 {
		return soften(cfg.BestEffort, fmt.Errorf("a provide would be refused for %s", strings.Join(refused, ", ")))
	}
	return nil
}

// reportFile asks for the report of one spec file, read as a provide reads it.
func reportFile(client *api.SanshainClient, cfg *config.SanshainConfig, f specFile, stability string) (*api.CompatibilityReport, error) {
	specData, err := os.ReadFile(f.path) //nolint:gosec // G304: the path is the specification file sanshain.yaml names
	if err != nil {
		return nil, fmt.Errorf("failed to read specification file %s: %w", f.path, err)
	}
	fmt.Printf("Checking %s %s (stability: %s) at %s...\n", api.ReportAPIType(f.apiType), cfg.ServiceName, stability, client.BaseURL)
	return client.CompatibilityReport(api.CompatibilityRequest{
		ProducerName: cfg.ServiceName,
		APIType:      f.apiType,
		Content:      api.NormalizeLineEndings(string(specData)),
		Stability:    stability,
	}, cfg.Compression)
}

// printReport writes the report of file: what was compared, the explanation,
// each break, then each proposal's text and its YAML as the service sent them.
func printReport(out io.Writer, r *api.CompatibilityReport, file string) {
	verdict := "accepted"
	if !r.Accepted {
		verdict = "refused"
		if r.Rule != "" {
			verdict += " (" + r.Rule + ")"
		}
	}
	_, _ = fmt.Fprintf(out, "Compatibility of %s %s (%s, %s) from %s: %s\n", r.ProducerName, r.Version, r.APIType, r.Stability, file, verdict)
	if r.Baseline != nil {
		line := fmt.Sprintf("Compared with %s (%s)", r.Baseline.Version, r.Baseline.Stability)
		if r.Impact != "" {
			line += ", impact " + r.Impact
		}
		_, _ = fmt.Fprintln(out, line)
	}
	if r.Explanation != "" {
		_, _ = fmt.Fprintln(out, r.Explanation)
	}
	for _, b := range r.Breaks {
		_, _ = fmt.Fprintf(out, "  %s %s: %s\n", b.Kind, b.Location, b.Message)
	}
	for _, p := range r.Proposals {
		_, _ = fmt.Fprintln(out, p.Text)
		_, _ = fmt.Fprint(out, p.YAML)
		if !strings.HasSuffix(p.YAML, "\n") {
			_, _ = fmt.Fprintln(out)
		}
	}
}
