// Package github reads where GitHub issues stand, for the reminders that wait for one to close.
package github

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/17tayyy/wong/memory/check"
)

const Endpoint = "https://api.github.com"

// Client reads GitHub's API with a token, or without one for public repositories alone, so it is a check.IssueReader.
type Client struct {
	// Token gives the token to read with, "" for none; it is asked for only when there is an issue to read.
	Token func(context.Context) string
	URL   string
	HTTP  *http.Client
}

var _ check.IssueReader = (*Client)(nil)

// New reads GitHub as this machine's user does: with GH_TOKEN or GITHUB_TOKEN, or as the gh CLI is signed in.
func New() *Client {
	return &Client{Token: userToken, URL: Endpoint, HTTP: &http.Client{Timeout: 5 * time.Second}}
}

func userToken(ctx context.Context) string {
	if t := cmp.Or(os.Getenv("GH_TOKEN"), os.Getenv("GITHUB_TOKEN")); t != "" {
		return t
	}
	out, _ := exec.CommandContext(ctx, "gh", "auth", "token", "--hostname", "github.com").Output()
	return strings.TrimSpace(string(out))
}

// Closed is an issue GitHub closed for a reason: any but completed, such as not planned or duplicate, cancels it.
func Closed(ref, reason string, at time.Time) check.Issue {
	issue := check.Issue{Identifier: ref, State: "closed", Type: "completed", ClosedAt: at}
	if reason != "" {
		issue.State = "closed as " + strings.ReplaceAll(reason, "_", " ")
	}
	if reason == "not_planned" || reason == "duplicate" {
		issue.Type = "canceled"
	}
	return issue
}

// Issues returns the issues it can read among refs such as acme/acme-api#15, by ref; the error says which it could not.
func (c *Client) Issues(ctx context.Context, refs []string) (map[string]check.Issue, error) {
	issues := map[string]check.Issue{}
	if len(refs) == 0 {
		return issues, nil
	}
	token := ""
	if c.Token != nil {
		token = c.Token(ctx)
	}
	var errs error
	for _, ref := range refs {
		issue, err := c.issue(ctx, token, ref)
		if err != nil {
			errs = errors.Join(errs, fmt.Errorf("%s: %w", ref, err))
			continue
		}
		issues[ref] = issue
	}
	return issues, errs
}

func (c *Client) issue(ctx context.Context, token, ref string) (check.Issue, error) {
	repo, number, _ := strings.Cut(ref, "#")
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || number == "" {
		return check.Issue{}, errors.New("not a GitHub issue")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.URL+"/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)+"/issues/"+url.PathEscape(number), nil)
	if err != nil {
		return check.Issue{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return check.Issue{}, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return check.Issue{}, errors.New("not found on GitHub; a private repository needs GH_TOKEN, or gh signed in")
	case resp.StatusCode != http.StatusOK:
		return check.Issue{}, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var out struct {
		State    string    `json:"state"`
		Reason   string    `json:"state_reason"`
		ClosedAt time.Time `json:"closed_at"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return check.Issue{}, err
	}
	if out.State != "closed" {
		return check.Issue{Identifier: ref, State: out.State, Type: "started"}, nil
	}
	return Closed(ref, out.Reason, out.ClosedAt), nil
}
