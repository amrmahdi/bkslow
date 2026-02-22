package buildkite

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// BuildParams holds the parsed components of a Buildkite build URL.
type BuildParams struct {
	Org         string
	Pipeline    string
	BuildNumber int
	JobID       string
	StepID      string // from ?sid= query param, resolved to JobID via build lookup
}

// ParseBuildURL extracts org, pipeline, build number, and optional job ID
// from a Buildkite URL. Supported formats:
//
//	https://buildkite.com/{org}/{pipeline}/builds/{number}[#{job-id}]
//	https://buildkite.com/{org}/{pipeline}/builds/{number}/steps/{step}?jid={job-id}[&tab=output]
func ParseBuildURL(rawURL string) (BuildParams, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return BuildParams{}, fmt.Errorf("invalid URL: %w", err)
	}

	if u.Host != "buildkite.com" {
		return BuildParams{}, fmt.Errorf("expected buildkite.com host, got %s", u.Host)
	}

	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")

	// Validate minimum path: /{org}/{pipeline}/builds/{number}[/steps/{step}]
	if len(parts) < 4 || parts[2] != "builds" {
		return BuildParams{}, fmt.Errorf("expected path /{org}/{pipeline}/builds/{number}, got %s", u.Path)
	}

	// Reject unexpected path segments (only /steps/{step} is allowed after build number)
	if len(parts) > 4 {
		if len(parts) != 6 || parts[4] != "steps" {
			return BuildParams{}, fmt.Errorf("expected path /{org}/{pipeline}/builds/{number}, got %s", u.Path)
		}
	}

	number, err := strconv.Atoi(parts[3])
	if err != nil {
		return BuildParams{}, fmt.Errorf("invalid build number %q: %w", parts[3], err)
	}

	// Job ID: prefer ?jid= query param, fall back to #fragment
	jobID := u.Query().Get("jid")
	if jobID == "" {
		jobID = u.Fragment
	}

	// Step ID: from ?sid= query param (resolved to job ID at runtime)
	stepID := u.Query().Get("sid")

	return BuildParams{
		Org:         parts[0],
		Pipeline:    parts[1],
		BuildNumber: number,
		JobID:       jobID,
		StepID:      stepID,
	}, nil
}
