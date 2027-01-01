package codehost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

var (
	// ErrHeadMoved means that the pull request has another commit than the one that was to be merged.
	ErrHeadMoved = errors.New("the pull request has another commit now")
	// ErrMergeRefused means that the hosting service does not let the pull request be merged.
	ErrMergeRefused = errors.New("the merge was refused")
	// ErrForbidden means that the application's credential lacks a permission for what was asked.
	ErrForbidden = errors.New("the application may not do this")
)

// maxMergeFiles is as many files of a pull request as are listed at once.
const maxMergeFiles = 100

// PullState is how a pull request is now.
type PullState struct {
	// NodeID names it for SetDraft.
	NodeID string
	// Head is the commit of its branch, and Base the branch it is to be merged into.
	Head, Base string
	// Open is false for one that is closed, merged or not of the repository's own branch.
	Open, Merged, Draft bool
	// MergeCommit is set if it is Merged.
	MergeCommit string
	// MergedByOwn says that it was merged with the application's credential, and not by somebody else.
	MergedByOwn bool
	// Mergeable says whether it has no conflict, and State whether the rules allow the merge. Both are unknown,
	// nil and "unknown", while the service works them out.
	Mergeable *bool
	State     string
	// Files and Lines are how much it changes. Unreadable says that a file has no text to read, such as a binary
	// one, or that not all files are listed.
	Files, Lines int
	Unreadable   bool
	// Listed is what each file changes, as far as the files were listed.
	Listed []PullFile
}

// MergeRules are what the hosting service demands before a branch takes a merge.
type MergeRules struct {
	// RequiredChecks says that checks have to pass.
	RequiredChecks bool
	// Bypass says that the application is, or may be, let by them.
	Bypass bool
}

// CommitState is a commit of the repository.
type CommitState struct {
	SHA     string
	Parents []string
	// Time is when it was committed.
	Time time.Time
}

// PullState implements Host.
func (g *GitHub) PullState(ctx context.Context, number int) (PullState, error) {
	var pull struct {
		NodeID      string `json:"node_id"`
		State       string `json:"state"`
		Merged      bool   `json:"merged"`
		MergeCommit string `json:"merge_commit_sha"`
		Draft       bool   `json:"draft"`
		MergedBy    struct {
			Login string `json:"login"`
		} `json:"merged_by"`
		Mergeable      *bool  `json:"mergeable"`
		MergeableState string `json:"mergeable_state"`
		ChangedFiles   int    `json:"changed_files"`
		Additions      int    `json:"additions"`
		Deletions      int    `json:"deletions"`
		Head           struct {
			SHA  string `json:"sha"`
			Repo *struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
		} `json:"head"`
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
	}
	if err := g.read(ctx, fmt.Sprintf("/pulls/%d", number), &pull); err != nil {
		return PullState{}, fmt.Errorf("read the pull request: %w", err)
	}
	own := pull.Head.Repo != nil && strings.EqualFold(pull.Head.Repo.FullName, g.repository)
	state := PullState{
		NodeID: pull.NodeID, Head: pull.Head.SHA, Base: pull.Base.Ref, Draft: pull.Draft, Merged: pull.Merged,
		Open: own && pull.State == "open" && !pull.Merged, Mergeable: pull.Mergeable, State: pull.MergeableState,
		Files: pull.ChangedFiles, Lines: pull.Additions + pull.Deletions,
	}
	if pull.Merged {
		state.MergeCommit = pull.MergeCommit
		login, err := g.ownLogin(ctx)
		if err != nil {
			return PullState{}, fmt.Errorf("find out who merged the pull request: %w", err)
		}
		state.MergedByOwn = strings.EqualFold(pull.MergedBy.Login, login)
	}
	if !state.Open {
		return state, nil
	}
	var files []struct {
		Filename string `json:"filename"`
		Previous string `json:"previous_filename"`
		Changes  int    `json:"changes"`
		Patch    string `json:"patch"`
	}
	if err := g.read(ctx, fmt.Sprintf("/pulls/%d/files?per_page=%d", number, maxMergeFiles), &files); err != nil {
		return PullState{}, fmt.Errorf("read the files of the pull request: %w", err)
	}
	state.Unreadable = len(files) != pull.ChangedFiles
	for _, file := range files {
		state.Unreadable = state.Unreadable || file.Patch == ""
		state.Listed = append(state.Listed, PullFile{Path: file.Filename, Previous: file.Previous, Lines: file.Changes, NoText: file.Patch == ""})
	}
	return state, nil
}

// PullFile is one file of a pull request.
type PullFile struct {
	// Previous is the name a renamed file had.
	Path, Previous string
	Lines          int
	// NoText says that there is nothing to read of the change.
	NoText bool
}

// Without is Files, Lines and Unreadable without the files at paths. A renamed file stays, and so does
// everything if not every file was listed.
func (p PullState) Without(paths []string) (files, lines int, unreadable bool) {
	if len(paths) == 0 || len(p.Listed) != p.Files {
		return p.Files, p.Lines, p.Unreadable
	}
	files, lines = p.Files, p.Lines
	for _, file := range p.Listed {
		if file.Previous == "" && slices.Contains(paths, file.Path) {
			files, lines = files-1, lines-file.Lines
			continue
		}
		unreadable = unreadable || file.NoText
	}
	return files, lines, unreadable
}

// ownLogin is the account that the hosting service names for what the application does.
func (g *GitHub) ownLogin(ctx context.Context) (string, error) {
	var account struct {
		Login string `json:"login"`
		Slug  string `json:"slug"`
	}
	credential, address := g.token, g.APIURL+"/user"
	if g.app != nil {
		proof, err := g.app.proof(time.Now())
		if err != nil {
			return "", err
		}
		credential, address = proof, g.APIURL+"/app"
	}
	body, _, err := g.requestAs(ctx, credential, http.MethodGet, address, nil, http.StatusOK, maxResponseBytes)
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(body, &account); err != nil {
		return "", errors.New("GitHub's answer about the account cannot be read")
	}
	if g.app != nil && account.Slug != "" {
		return account.Slug + "[bot]", nil
	}
	if g.app == nil && account.Login != "" {
		return account.Login, nil
	}
	return "", errors.New("GitHub's answer about the account cannot be read")
}

// SetDraft implements Host.
func (g *GitHub) SetDraft(ctx context.Context, nodeID string, draft bool) error {
	mutation := "markPullRequestReadyForReview"
	if draft {
		mutation = "convertPullRequestToDraft"
	}
	payload, err := json.Marshal(map[string]any{
		"query":     "mutation($id: ID!) { " + mutation + "(input: {pullRequestId: $id}) { clientMutationId } }",
		"variables": map[string]string{"id": nodeID},
	})
	if err != nil {
		return err
	}
	body, _, err := g.request(ctx, http.MethodPost, g.APIURL+"/graphql", payload, http.StatusOK, maxResponseBytes)
	if err != nil {
		return fmt.Errorf("change whether the pull request is a draft: %w", err)
	}
	var reply struct {
		Errors []*graphError `json:"errors"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return errors.New("change whether the pull request is a draft: GitHub's answer cannot be read")
	}
	if len(reply.Errors) > 0 && reply.Errors[0] != nil {
		return fmt.Errorf("change whether the pull request is a draft: %w", fault.Mark(reply.Errors[0], reply.Errors[0].kind()))
	}
	return nil
}

// Merge implements Host. The commits of the branch become one with title and message.
func (g *GitHub) Merge(ctx context.Context, number int, commit, title, message string) (string, error) {
	payload, err := json.Marshal(map[string]string{"sha": commit, "merge_method": "squash", "commit_title": title, "commit_message": message})
	if err != nil {
		return "", err
	}
	body, err := g.call(ctx, http.MethodPut, fmt.Sprintf("/pulls/%d/merge", number), payload, http.StatusOK)
	if refusal := (*refusal)(nil); errors.As(err, &refusal) {
		switch refusal.status {
		case http.StatusConflict:
			return "", fmt.Errorf("%w: %w", ErrHeadMoved, err)
		case http.StatusMethodNotAllowed:
			return "", fmt.Errorf("%w: %w", ErrMergeRefused, err)
		}
	}
	if err != nil {
		return "", fmt.Errorf("merge the pull request: %w", err)
	}
	var merged struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(body, &merged); err != nil || merged.SHA == "" {
		return "", fault.Mark(errors.New("merge the pull request: GitHub's answer cannot be read"), fault.Temporary)
	}
	return merged.SHA, nil
}

// MergeRules implements Host. It sees the rules of rulesets only, not branch protection.
func (g *GitHub) MergeRules(ctx context.Context, branch string) (MergeRules, error) {
	var rules []struct {
		Type       string `json:"type"`
		Ruleset    int64  `json:"ruleset_id"`
		Parameters struct {
			Checks []json.RawMessage `json:"required_status_checks"`
		} `json:"parameters"`
	}
	if err := g.read(ctx, "/rules/branches/"+url.PathEscape(branch)+"?per_page=100", &rules); err != nil {
		return MergeRules{}, fmt.Errorf("read the rules of the branch: %w", err)
	}
	var found MergeRules
	for _, rule := range rules {
		found.RequiredChecks = found.RequiredChecks || rule.Type == "required_status_checks" && len(rule.Parameters.Checks) > 0
	}
	// Without required checks nothing is merged, so nothing more has to be known.
	if !found.RequiredChecks {
		return found, nil
	}
	seen := map[int64]bool{}
	for _, rule := range rules {
		if seen[rule.Ruleset] {
			continue
		}
		seen[rule.Ruleset] = true
		var ruleset struct {
			Bypass string `json:"current_user_can_bypass"`
		}
		if err := g.read(ctx, fmt.Sprintf("/rulesets/%d", rule.Ruleset), &ruleset); err != nil {
			return MergeRules{}, fmt.Errorf("read a ruleset: %w", err)
		}
		found.Bypass = found.Bypass || ruleset.Bypass != "never"
	}
	return found, nil
}

// Commit implements Host.
func (g *GitHub) Commit(ctx context.Context, ref string) (CommitState, error) {
	var answer struct {
		SHA     string `json:"sha"`
		Parents []struct {
			SHA string `json:"sha"`
		} `json:"parents"`
		Commit struct {
			Committer struct {
				Date time.Time `json:"date"`
			} `json:"committer"`
		} `json:"commit"`
	}
	if err := g.read(ctx, "/commits/"+url.PathEscape(ref), &answer); err != nil {
		return CommitState{}, fmt.Errorf("read a commit: %w", err)
	}
	if answer.SHA == "" {
		return CommitState{}, errors.New("read a commit: GitHub's answer has no commit")
	}
	commit := CommitState{SHA: answer.SHA, Time: answer.Commit.Committer.Date}
	for _, parent := range answer.Parents {
		commit.Parents = append(commit.Parents, parent.SHA)
	}
	return commit, nil
}

// read gets a part of the repository as JSON.
func (g *GitHub) read(ctx context.Context, path string, into any) error {
	// A list of files holds their differences.
	body, _, err := g.request(ctx, http.MethodGet, g.repositoryURL()+path, nil, http.StatusOK, maxCommentsBytes)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, into); err != nil {
		return errors.New("GitHub's answer cannot be read")
	}
	return nil
}
