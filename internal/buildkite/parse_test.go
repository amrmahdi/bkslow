package buildkite

import (
	"testing"
)

func TestParseBuildURL(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		want    BuildParams
		wantErr bool
	}{
		{
			name: "basic URL",
			url:  "https://buildkite.com/vllm/ci/builds/51887",
			want: BuildParams{Org: "vllm", Pipeline: "ci", BuildNumber: 51887},
		},
		{
			name: "URL with job ID fragment",
			url:  "https://buildkite.com/vllm/ci/builds/51887#019c6a67-63e3-4cc2-8d93-60de0f3b2933",
			want: BuildParams{Org: "vllm", Pipeline: "ci", BuildNumber: 51887, JobID: "019c6a67-63e3-4cc2-8d93-60de0f3b2933"},
		},
		{
			name: "hyphenated org and pipeline",
			url:  "https://buildkite.com/my-org/my-pipeline/builds/42",
			want: BuildParams{Org: "my-org", Pipeline: "my-pipeline", BuildNumber: 42},
		},
		{
			name:    "wrong host",
			url:     "https://example.com/vllm/ci/builds/51887",
			wantErr: true,
		},
		{
			name:    "missing builds segment",
			url:     "https://buildkite.com/vllm/ci/51887",
			wantErr: true,
		},
		{
			name:    "too few path segments",
			url:     "https://buildkite.com/vllm/ci",
			wantErr: true,
		},
		{
			name:    "non-numeric build number",
			url:     "https://buildkite.com/vllm/ci/builds/abc",
			wantErr: true,
		},
		{
			name: "step URL with jid query param",
			url:  "https://buildkite.com/vllm/ci/builds/51887/steps/canvas?jid=019c6a67-63e3-4cc2-8d93-60de0f3b2933&tab=output",
			want: BuildParams{Org: "vllm", Pipeline: "ci", BuildNumber: 51887, JobID: "019c6a67-63e3-4cc2-8d93-60de0f3b2933"},
		},
		{
			name: "step URL with jid only",
			url:  "https://buildkite.com/vllm/ci/builds/51887/steps/my-step?jid=abc-123",
			want: BuildParams{Org: "vllm", Pipeline: "ci", BuildNumber: 51887, JobID: "abc-123"},
		},
		{
			name:    "invalid extra path segments",
			url:     "https://buildkite.com/vllm/ci/builds/51887/something/else",
			wantErr: true,
		},
		{
			name: "step URL with sid query param",
			url:  "https://buildkite.com/vllm/ci/builds/52580/steps/canvas?sid=019c7fc2-b597-4fb3-8488-5fd8360145b9",
			want: BuildParams{Org: "vllm", Pipeline: "ci", BuildNumber: 52580, StepID: "019c7fc2-b597-4fb3-8488-5fd8360145b9"},
		},
		{
			name: "step URL with sid and tab",
			url:  "https://buildkite.com/vllm/ci/builds/52580/steps/canvas?sid=019c7fc2-b597-4fb3-8488-5fd8360145b9&tab=output",
			want: BuildParams{Org: "vllm", Pipeline: "ci", BuildNumber: 52580, StepID: "019c7fc2-b597-4fb3-8488-5fd8360145b9"},
		},
		{
			name:    "invalid URL",
			url:     "://not-a-url",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseBuildURL(tt.url)
			if (err != nil) != tt.wantErr {
				t.Errorf("ParseBuildURL(%q) error = %v, wantErr %v", tt.url, err, tt.wantErr)
				return
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("ParseBuildURL(%q) = %+v, want %+v", tt.url, got, tt.want)
			}
		})
	}
}
