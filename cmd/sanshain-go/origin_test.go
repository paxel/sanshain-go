package main

import (
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paxel/sanshain-go/v2/internal/config"
)

// noRunnerBranch blanks every variable that names a branch, so a run on CI
// sees only what the test sets.
var noRunnerBranch = []string{
	"SANSHAIN_BRANCH=", "GITHUB_HEAD_REF=", "GITHUB_REF_NAME=", "GITHUB_BASE_REF=",
	"CI_MERGE_REQUEST_SOURCE_BRANCH_NAME=", "CI_COMMIT_REF_NAME=", "CI_MERGE_REQUEST_TARGET_BRANCH_NAME=",
	"CHANGE_BRANCH=", "BRANCH_NAME=", "CHANGE_TARGET=",
}

// A provide sends the branch of the git HEAD beside sanshain.yaml when nothing
// else names one; the flag beats it, and the runner names the target.
func TestMain_ProvideSendsTheGitBranch(t *testing.T) {
	ws := newWarnServer(t, http.StatusOK, recordedCatalog)
	cfgPath := warnProject(t, ws.URL, "")
	writeFile(t, filepath.Join(filepath.Dir(cfgPath), ".git", "HEAD"), "ref: refs/heads/feature/x\n")

	if stdout, _, code := runMain(t, noRunnerBranch, "--config", cfgPath, "provide"); code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, stdout)
	}
	env := append(append([]string(nil), noRunnerBranch...), "GITHUB_BASE_REF=main")
	if stdout, _, code := runMain(t, env, "--config", cfgPath, "-branch", "flagged", "provide"); code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, stdout)
	}
	seen := ws.seen()
	if len(seen) != 2 {
		t.Fatalf("expected two provides, got %v", seen)
	}
	if b := seen[0].body; b["git_branch"] != "feature/x" || b["git_target_branch"] != nil {
		t.Errorf("want the branch of HEAD and no target, got %v", b)
	}
	if b := seen[1].body; b["git_branch"] != "flagged" || b["git_target_branch"] != "main" {
		t.Errorf("want the flag and the runner's target, got %v", b)
	}
}

// Every require sends the hash of the requires section: on the query of a
// single-endpoint require, in the body of a bundle.
func TestMain_RequireSendsTheRequiresHash(t *testing.T) {
	ws := newWarnServer(t, http.StatusOK, recordedCatalog)
	cfgPath := warnProject(t, ws.URL, "")
	cfg, err := config.LoadConfig(cfgPath, io.Discard, false)
	if err != nil {
		t.Fatal(err)
	}
	want := cfg.RequiresHash()
	if len(want) != 64 {
		t.Fatalf("expected a hash, got %q", want)
	}
	if stdout, _, code := runMain(t, nil, "--config", cfgPath, "require"); code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, stdout)
	}
	seen := ws.seen()
	if len(seen) != 2 {
		t.Fatalf("expected a require and a bundle, got %v", seen)
	}
	for _, r := range seen {
		got := ""
		if strings.HasPrefix(r.path, "/require-bundle") {
			got, _ = r.body["requires_hash"].(string)
		} else {
			q, _ := url.ParseQuery(r.query)
			got = q.Get("requires_hash")
		}
		if got != want {
			t.Errorf("%s: want %s, got %q", r.path, want, got)
		}
	}
}
