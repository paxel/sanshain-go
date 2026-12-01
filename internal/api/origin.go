package api

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Origin is what the pipeline knows about why a provide runs: where the build
// ran, the pull or merge request behind it, the tickets it closes, one line
// of intent and the git branch it was built from, with the branch its change
// targets. Sanshain stores it with the version (the latest provide that
// carries any of it wins; a byte-identical re-provide only fills an empty one).
// Embedded into the provide payloads; every field is omitted when unset, since
// the server refuses explicit nulls on a payload that denies unknown shapes.
type Origin struct {
	BuildURL  string   `json:"build_url,omitempty"`
	ChangeURL string   `json:"change_url,omitempty"`
	Tickets   []string `json:"tickets,omitempty"`
	Note      string   `json:"note,omitempty"`
	// Sanshain Service 2.18.0 and later; an older one refuses them.
	GitBranch       string `json:"git_branch,omitempty"`
	GitTargetBranch string `json:"git_target_branch,omitempty"`
}

// ResolveOrigin resolves the origin of this build: an explicit flag first, then
// SANSHAIN_BUILD_URL / SANSHAIN_CHANGE_URL / SANSHAIN_TICKETS / SANSHAIN_NOTE,
// and for the build and change URL the runner's own variables on GitHub
// Actions, GitLab CI and Jenkins. Tickets and the note are human intent and
// never come from the runner. The source branch comes from the flag,
// SANSHAIN_BRANCH or the runner, and only when none names one from gitHead,
// the branch in the repository's HEAD file; the target branch comes from the
// runner alone.
func ResolveOrigin(buildURL, changeURL, tickets, note, branch string, getenv func(string) string, gitHead func() string) Origin {
	o := Origin{
		BuildURL:        first(buildURL, getenv("SANSHAIN_BUILD_URL"), runnerBuildURL(getenv)),
		ChangeURL:       first(changeURL, getenv("SANSHAIN_CHANGE_URL"), runnerChangeURL(getenv)),
		Note:            first(note, getenv("SANSHAIN_NOTE")),
		GitBranch:       first(branch, getenv("SANSHAIN_BRANCH"), runnerBranch(getenv)),
		GitTargetBranch: first(getenv("GITHUB_BASE_REF"), getenv("CI_MERGE_REQUEST_TARGET_BRANCH_NAME"), getenv("CHANGE_TARGET")),
	}
	if o.GitBranch == "" {
		o.GitBranch = first(gitHead())
	}
	for _, raw := range strings.Split(first(tickets, getenv("SANSHAIN_TICKETS")), ",") {
		id := strings.TrimSpace(raw)
		if id == "" || contains(o.Tickets, id) {
			continue
		}
		o.Tickets = append(o.Tickets, id)
	}
	return o
}

// IsZero reports whether the origin says nothing.
func (o Origin) IsZero() bool {
	return o.BuildURL == "" && o.ChangeURL == "" && len(o.Tickets) == 0 && o.Note == "" && !o.hasGitBranch()
}

// hasGitBranch reports whether the origin names a source or a target branch.
func (o Origin) hasGitBranch() bool {
	return o.GitBranch != "" || o.GitTargetBranch != ""
}

// runnerBranch is the source branch the runner names: on GitHub Actions
// GITHUB_HEAD_REF for a pull request, else GITHUB_REF_NAME; on GitLab CI the
// merge request's CI_MERGE_REQUEST_SOURCE_BRANCH_NAME, else
// CI_COMMIT_REF_NAME; on Jenkins CHANGE_BRANCH, else BRANCH_NAME.
func runnerBranch(getenv func(string) string) string {
	return first(getenv("GITHUB_HEAD_REF"), getenv("GITHUB_REF_NAME"),
		getenv("CI_MERGE_REQUEST_SOURCE_BRANCH_NAME"), getenv("CI_COMMIT_REF_NAME"),
		getenv("CHANGE_BRANCH"), getenv("BRANCH_NAME"))
}

// GitHead is the branch git has checked out for dir, read from HEAD in the
// repository's git directory: the last resort for the source branch. dir or
// the closest parent that holds .git is the work tree; a .git file (a linked
// work tree, a submodule) names the git directory in its gitdir: line. No git
// program runs. A detached HEAD, a directory outside a repository or an
// unreadable file give "", without a warning.
func GitHead(dir string) string {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for {
		info, err := os.Stat(filepath.Join(dir, ".git"))
		switch {
		case err == nil && info.IsDir():
			return branchIn(filepath.Join(dir, ".git"))
		case err == nil && info.Mode().IsRegular():
			gitDir, ok := strings.CutPrefix(firstLine(os.DirFS(dir), ".git"), "gitdir:")
			if !ok {
				return ""
			}
			gitDir = strings.TrimSpace(gitDir)
			if !filepath.IsAbs(gitDir) {
				gitDir = filepath.Join(dir, gitDir)
			}
			return branchIn(gitDir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// branchIn is the branch HEAD of a git directory names, "" for a detached HEAD.
func branchIn(gitDir string) string {
	name, ok := strings.CutPrefix(firstLine(os.DirFS(gitDir), "HEAD"), "ref: refs/heads/")
	if !ok {
		return ""
	}
	return strings.TrimSpace(name)
}

// firstLine is the first line of a file, trimmed; "" when it cannot be read.
func firstLine(fsys fs.FS, name string) string {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(data), "\n")
	return strings.TrimSpace(line)
}

func runnerBuildURL(getenv func(string) string) string {
	server, repo, run := getenv("GITHUB_SERVER_URL"), getenv("GITHUB_REPOSITORY"), getenv("GITHUB_RUN_ID")
	if present(server) && present(repo) && present(run) {
		return strings.TrimSpace(server) + "/" + strings.TrimSpace(repo) + "/actions/runs/" + strings.TrimSpace(run)
	}
	return first(getenv("CI_JOB_URL"), getenv("BUILD_URL"))
}

func runnerChangeURL(getenv func(string) string) string {
	server, repo, ref := getenv("GITHUB_SERVER_URL"), getenv("GITHUB_REPOSITORY"), strings.TrimSpace(getenv("GITHUB_REF"))
	if present(server) && present(repo) && strings.HasPrefix(ref, "refs/pull/") {
		parts := strings.Split(ref, "/")
		if len(parts) >= 3 && parts[2] != "" {
			return strings.TrimSpace(server) + "/" + strings.TrimSpace(repo) + "/pull/" + parts[2]
		}
	}
	project, iid := getenv("CI_MERGE_REQUEST_PROJECT_URL"), getenv("CI_MERGE_REQUEST_IID")
	if present(project) && present(iid) {
		return strings.TrimSpace(project) + "/-/merge_requests/" + strings.TrimSpace(iid)
	}
	return first(getenv("CHANGE_URL"))
}

func first(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func present(v string) bool { return strings.TrimSpace(v) != "" }

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
