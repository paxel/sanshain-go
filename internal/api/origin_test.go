package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// noGit stands for a directory outside any repository.
func noGit() string { return "" }

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestResolveOrigin_NothingKnownIsZero(t *testing.T) {
	o := ResolveOrigin("", "", "", "", "", env(nil), noGit)
	if !o.IsZero() {
		t.Fatalf("want zero origin, got %+v", o)
	}
	b, _ := json.Marshal(ProvidePayload{ProducerName: "p", OpenAPIYaml: "x", Stability: "snapshot"})
	if string(b) != `{"producername":"p","openapi_yaml":"x","stability":"snapshot"}` {
		t.Errorf("a zero origin must add no fields: %s", b)
	}
}

func TestResolveOrigin_FlagsBeatEnvironmentBeatsRunner(t *testing.T) {
	e := env(map[string]string{
		"SANSHAIN_BUILD_URL": "https://ci/env", "SANSHAIN_CHANGE_URL": "https://git/env",
		"SANSHAIN_TICKETS": "ENV-1", "SANSHAIN_NOTE": "env", "BUILD_URL": "https://jenkins/7",
	})
	o := ResolveOrigin(" https://ci/flag ", "https://git/flag", "A-1, A-2 ,A-1,", " flag ", "", e, noGit)
	want := Origin{BuildURL: "https://ci/flag", ChangeURL: "https://git/flag", Tickets: []string{"A-1", "A-2"}, Note: "flag"}
	if !reflect.DeepEqual(o, want) {
		t.Fatalf("got %+v, want %+v", o, want)
	}
	o = ResolveOrigin("", "", "", "", "", e, noGit)
	if o.BuildURL != "https://ci/env" || o.Note != "env" || !reflect.DeepEqual(o.Tickets, []string{"ENV-1"}) {
		t.Errorf("SANSHAIN_* must beat the runner: %+v", o)
	}
}

func TestResolveOrigin_Runners(t *testing.T) {
	gh := env(map[string]string{
		"GITHUB_SERVER_URL": "https://github.com", "GITHUB_REPOSITORY": "acme/orders",
		"GITHUB_RUN_ID": "123", "GITHUB_REF": "refs/pull/42/merge",
	})
	if o := ResolveOrigin("", "", "", "", "", gh, noGit); o.BuildURL != "https://github.com/acme/orders/actions/runs/123" ||
		o.ChangeURL != "https://github.com/acme/orders/pull/42" {
		t.Errorf("GitHub: %+v", o)
	}
	gl := env(map[string]string{
		"CI_JOB_URL": "https://gitlab/acme/orders/-/jobs/7", "CI_MERGE_REQUEST_PROJECT_URL": "https://gitlab/acme/orders",
		"CI_MERGE_REQUEST_IID": "12",
	})
	if o := ResolveOrigin("", "", "", "", "", gl, noGit); o.BuildURL != "https://gitlab/acme/orders/-/jobs/7" ||
		o.ChangeURL != "https://gitlab/acme/orders/-/merge_requests/12" {
		t.Errorf("GitLab: %+v", o)
	}
	jk := env(map[string]string{"BUILD_URL": "https://jenkins/job/7/", "CHANGE_URL": "https://bitbucket/pr/5"})
	if o := ResolveOrigin("", "", "", "", "", jk, noGit); o.BuildURL != "https://jenkins/job/7/" || o.ChangeURL != "https://bitbucket/pr/5" {
		t.Errorf("Jenkins: %+v", o)
	}
	push := env(map[string]string{"GITHUB_SERVER_URL": "https://github.com", "GITHUB_REPOSITORY": "a/b", "GITHUB_REF": "refs/heads/main"})
	if o := ResolveOrigin("", "", "", "", "", push, noGit); o.ChangeURL != "" {
		t.Errorf("a push build belongs to no change: %+v", o)
	}
}

func TestOrigin_IsFlattenedIntoEveryProvidePayload(t *testing.T) {
	o := Origin{ChangeURL: "https://git/pull/7", Tickets: []string{"ORD-7"}, Note: "why"}
	for _, p := range []any{
		ProvidePayload{ProducerName: "p", Origin: o},
		ProvideAsyncAPIPayload{ProducerName: "p", Origin: o},
		ProvideProtoPayload{ProducerName: "p", Origin: o},
	} {
		b, _ := json.Marshal(p)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		if m["change_url"] != "https://git/pull/7" || m["note"] != "why" || m["tickets"] == nil {
			t.Errorf("origin not flattened: %s", b)
		}
		if _, ok := m["build_url"]; ok {
			t.Errorf("unset build_url must be omitted: %s", b)
		}
	}
}

// A service before 2.9.0 refuses the origin by name: the provide is repeated
// without it instead of failing the build.
func TestProvide_RepeatsWithoutTheOriginWhenAnOldServerRefusesIt(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if strings.Contains(string(b), `"note"`) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte("Failed to deserialize the JSON body into the target type: unknown field `note`"))
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"version":"1.0.0","stability":"snapshot","content_hash":"h","changes":{}}`))
	}))
	defer srv.Close()
	c := NewSanshainClient(srv.URL, "", false)
	resp, err := c.Provide(ProvidePayload{ProducerName: "p", OpenAPIYaml: "x", Stability: "snapshot", Origin: Origin{Note: "why"}}, false)
	if err != nil || resp == nil || resp.Version != "1.0.0" {
		t.Fatalf("want the repeated provide to succeed, got %v, %v", resp, err)
	}
	if len(bodies) != 2 || strings.Contains(bodies[1], "note") {
		t.Fatalf("want a second request without the origin, got %q", bodies)
	}
}

// The source branch: the flag, then SANSHAIN_BRANCH, then the runner, and the
// repository's HEAD only when none names one. The target comes from the
// runner alone.
func TestResolveOrigin_BranchPrecedence(t *testing.T) {
	asked := false
	head := func() string { asked = true; return " from-head " }
	all := map[string]string{
		"SANSHAIN_BRANCH": "env", "GITHUB_HEAD_REF": "gh-head", "GITHUB_REF_NAME": "gh-ref",
		"CI_MERGE_REQUEST_SOURCE_BRANCH_NAME": "gl-mr", "CI_COMMIT_REF_NAME": "gl-ref",
		"CHANGE_BRANCH": "jk-change", "BRANCH_NAME": "jk-branch",
	}
	order := []struct{ unset, want string }{
		{"", "flag"}, {"flag", "env"}, {"SANSHAIN_BRANCH", "gh-head"}, {"GITHUB_HEAD_REF", "gh-ref"},
		{"GITHUB_REF_NAME", "gl-mr"}, {"CI_MERGE_REQUEST_SOURCE_BRANCH_NAME", "gl-ref"},
		{"CI_COMMIT_REF_NAME", "jk-change"}, {"CHANGE_BRANCH", "jk-branch"}, {"BRANCH_NAME", "from-head"},
	}
	flag := " flag "
	for _, step := range order {
		if step.unset == "flag" {
			flag = ""
		} else {
			delete(all, step.unset)
		}
		asked = false
		o := ResolveOrigin("", "", "", "", flag, env(all), head)
		if o.GitBranch != step.want {
			t.Errorf("without %q: want %q, got %q", step.unset, step.want, o.GitBranch)
		}
		if asked != (step.want == "from-head") {
			t.Errorf("without %q: HEAD asked = %v", step.unset, asked)
		}
		if o.IsZero() {
			t.Errorf("an origin with a branch is not zero: %+v", o)
		}
	}

	for name, want := range map[string]string{
		"GITHUB_BASE_REF": "main", "CI_MERGE_REQUEST_TARGET_BRANCH_NAME": "develop", "CHANGE_TARGET": "release",
	} {
		o := ResolveOrigin("", "", "", "", "", env(map[string]string{name: want}), noGit)
		if o.GitTargetBranch != want || o.GitBranch != "" {
			t.Errorf("%s: got %+v", name, o)
		}
	}
	o := ResolveOrigin("", "", "", "", "", env(map[string]string{"GITHUB_BASE_REF": "main", "CHANGE_TARGET": "other"}), noGit)
	if o.GitTargetBranch != "main" {
		t.Errorf("GitHub's target first, got %q", o.GitTargetBranch)
	}
}

func TestOrigin_GitBranchesAreSentOnlyWhenSet(t *testing.T) {
	b, _ := json.Marshal(ProvidePayload{ProducerName: "p", Origin: Origin{GitBranch: "feature/x", GitTargetBranch: "main"}})
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if m["git_branch"] != "feature/x" || m["git_target_branch"] != "main" {
		t.Errorf("branches not flattened: %s", b)
	}
	b, _ = json.Marshal(ProvidePayload{ProducerName: "p", Origin: Origin{Note: "why"}})
	if strings.Contains(string(b), "git_") {
		t.Errorf("unset branches must be omitted: %s", b)
	}
}

func writeGitFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The branch is read from HEAD, walking up to .git; a .git file names the
// git directory, relative to the work tree or absolute.
func TestGitHead(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	writeGitFile(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/feature/x\n")
	nested := filepath.Join(repo, "a", "b")
	if err := os.MkdirAll(nested, 0o750); err != nil {
		t.Fatal(err)
	}
	if got := GitHead(nested); got != "feature/x" {
		t.Errorf("walk up: got %q", got)
	}
	if got := GitHead(repo); got != "feature/x" {
		t.Errorf("work tree: got %q", got)
	}

	// A linked work tree: an absolute gitdir.
	wt := filepath.Join(root, "worktree")
	writeGitFile(t, filepath.Join(repo, ".git", "worktrees", "wt", "HEAD"), "ref: refs/heads/hotfix\n")
	writeGitFile(t, filepath.Join(wt, ".git"), "gitdir: "+filepath.Join(repo, ".git", "worktrees", "wt")+"\n")
	if got := GitHead(wt); got != "hotfix" {
		t.Errorf("linked work tree: got %q", got)
	}

	// A submodule: a gitdir relative to the work tree.
	sub := filepath.Join(repo, "sub")
	writeGitFile(t, filepath.Join(repo, ".git", "modules", "sub", "HEAD"), "ref: refs/heads/sub-main\n")
	writeGitFile(t, filepath.Join(sub, ".git"), "gitdir: ../.git/modules/sub\n")
	if got := GitHead(sub); got != "sub-main" {
		t.Errorf("submodule: got %q", got)
	}

	cases := map[string]func(dir string){
		"detached HEAD": func(dir string) {
			writeGitFile(t, filepath.Join(dir, ".git", "HEAD"), "4b825dc642cb6eb9a060e54bf8d69288fbee4904\n")
		},
		"empty HEAD":   func(dir string) { writeGitFile(t, filepath.Join(dir, ".git", "HEAD"), "") },
		"empty name":   func(dir string) { writeGitFile(t, filepath.Join(dir, ".git", "HEAD"), "ref: refs/heads/ \n") },
		"no HEAD":      func(dir string) { writeGitFile(t, filepath.Join(dir, ".git", "config"), "") },
		"empty .git":   func(dir string) { writeGitFile(t, filepath.Join(dir, ".git"), "") },
		"not a gitdir": func(dir string) { writeGitFile(t, filepath.Join(dir, ".git"), "nonsense\n") },
		"missing gitdir": func(dir string) {
			writeGitFile(t, filepath.Join(dir, ".git"), "gitdir: does/not/exist\n")
		},
	}
	for name, setup := range cases {
		dir := filepath.Join(root, strings.ReplaceAll(name, " ", "-"))
		setup(dir)
		if got := GitHead(dir); got != "" {
			t.Errorf("%s: want no branch, got %q", name, got)
		}
	}
}

// Outside any repository there is no branch. The temporary directory may lie
// inside one on a developer's machine, so only a directory whose parents hold
// no .git is asked.
func TestGitHead_OutsideARepository(t *testing.T) {
	dir := t.TempDir()
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			t.Skip("the temporary directory lies inside a repository")
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	if got := GitHead(dir); got != "" {
		t.Errorf("want no branch, got %q", got)
	}
}

// A service before 2.18.0 refuses the git branches by name: the provide is
// repeated without them, the rest of the origin kept, also when the service
// refuses the annotations first.
func TestProvide_RepeatsWithoutTheGitBranchWhenAnOldServiceRefusesIt(t *testing.T) {
	for _, refuses := range [][]string{{"git_branch"}, {"git_target_branch"}, {"annotations", "git_branch"}} {
		rec := newRecorder(t, http.StatusUnprocessableEntity, provideAnswer, refuses...)
		c := NewSanshainClient(rec.URL, "", false)
		origin := Origin{BuildURL: "https://ci/1", GitBranch: "feature/x", GitTargetBranch: "main"}
		resp, err := c.Provide(ProvidePayload{ProducerName: "p", OpenAPIYaml: "x", Stability: "snapshot", Origin: origin, Annotations: filledExample()}, false)
		if err != nil || resp == nil || resp.Version != "1.0.0" {
			t.Fatalf("%v: want the repeated provide to succeed, got %v, %v", refuses, resp, err)
		}
		last := rec.bodies[len(rec.bodies)-1]
		_, branch := last["git_branch"]
		_, target := last["git_target_branch"]
		if len(rec.bodies) != len(refuses)+1 || branch || target || last["build_url"] != "https://ci/1" {
			t.Errorf("%v: want the repeat without the branches but with the origin, got %d requests, %v", refuses, len(rec.bodies), last)
		}
	}
}

// A refusal of the branch's value is no refusal of the field: the provide fails.
func TestProvide_AnInvalidBranchFailsTheProvide(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error":"git_branch must not contain whitespace"}`))
	}))
	defer srv.Close()
	c := NewSanshainClient(srv.URL, "", false)
	_, err := c.Provide(ProvidePayload{ProducerName: "p", OpenAPIYaml: "x", Stability: "snapshot", Origin: Origin{GitBranch: "a b"}}, false)
	if err == nil || !strings.Contains(err.Error(), "whitespace") {
		t.Errorf("want the 422 to fail the provide, got %v", err)
	}
}
