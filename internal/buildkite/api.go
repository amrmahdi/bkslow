package buildkite

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/buildkite/go-buildkite/v4"
)

// FetchBuild retrieves a build and its jobs from the Buildkite API.
func FetchBuild(token string, params BuildParams) (buildkite.Build, error) {
	client, err := buildkite.NewOpts(
		buildkite.WithTokenAuth(token),
		buildkite.WithUserAgent("bkslow/0.1.0"),
		buildkite.WithHTTPClient(&http.Client{Timeout: 30 * time.Second}),
	)
	if err != nil {
		return buildkite.Build{}, fmt.Errorf("creating client: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	build, _, err := client.Builds.Get(ctx, params.Org, params.Pipeline,
		strconv.Itoa(params.BuildNumber), nil)
	if err != nil {
		return buildkite.Build{}, fmt.Errorf("fetching build %d: %w", params.BuildNumber, err)
	}

	return build, nil
}

// FetchJobLog retrieves the full job log (content + header times) for a specific job.
func FetchJobLog(token string, params BuildParams) (buildkite.JobLog, error) {
	client, err := buildkite.NewOpts(
		buildkite.WithTokenAuth(token),
		buildkite.WithUserAgent("bkslow/0.1.0"),
		buildkite.WithHTTPClient(&http.Client{Timeout: 30 * time.Second}),
	)
	if err != nil {
		return buildkite.JobLog{}, fmt.Errorf("creating client: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	jobLog, _, err := client.Jobs.GetJobLog(ctx, params.Org, params.Pipeline,
		strconv.Itoa(params.BuildNumber), params.JobID)
	if err != nil {
		return buildkite.JobLog{}, fmt.Errorf("fetching job log: %w", err)
	}

	return jobLog, nil
}
