package buildkite

import (
	"encoding/json"
	"sort"
	"time"

	"github.com/buildkite/go-buildkite/v4"
)

// Timeline is the processed view of a build's job timings.
type Timeline struct {
	BuildNumber int
	OrgPipeline string
	State       string
	Branch      string
	Commit      string
	TotalDur    time.Duration
	Entries     []TimelineEntry
}

// MarshalJSON produces a human-friendly JSON representation with formatted durations.
func (tl Timeline) MarshalJSON() ([]byte, error) {
	type entry struct {
		Name     string `json:"name"`
		State    string `json:"state"`
		JobType  string `json:"job_type"`
		JobID    string `json:"job_id"`
		QueueDur string `json:"queue_duration"`
		ExecDur  string `json:"exec_duration"`
		TotalDur string `json:"total_duration"`
	}
	type out struct {
		BuildNumber int     `json:"build_number"`
		OrgPipeline string  `json:"org_pipeline"`
		State       string  `json:"state"`
		Branch      string  `json:"branch"`
		Commit      string  `json:"commit"`
		TotalDur    string  `json:"total_duration"`
		Entries     []entry `json:"entries"`
	}
	o := out{
		BuildNumber: tl.BuildNumber,
		OrgPipeline: tl.OrgPipeline,
		State:       tl.State,
		Branch:      tl.Branch,
		Commit:      tl.Commit,
		TotalDur:    tl.TotalDur.Round(time.Second).String(),
	}
	for _, e := range tl.Entries {
		o.Entries = append(o.Entries, entry{
			Name:     e.Name,
			State:    e.State,
			JobType:  e.JobType,
			JobID:    e.JobID,
			QueueDur: e.QueueDur.Round(time.Second).String(),
			ExecDur:  e.ExecDur.Round(time.Second).String(),
			TotalDur: e.TotalDur.Round(time.Second).String(),
		})
	}
	return json.Marshal(o)
}

// TimelineEntry represents a single job's timing in the waterfall.
type TimelineEntry struct {
	Name       string
	State      string
	JobType    string
	JobID      string
	QueueStart time.Duration // relative to build creation
	ExecStart  time.Duration
	ExecEnd    time.Duration
	QueueDur   time.Duration
	ExecDur    time.Duration
	TotalDur   time.Duration
}

// BuildTimeline transforms a Buildkite build into a Timeline for rendering.
func BuildTimeline(build buildkite.Build, params BuildParams, jobType string, sortBy string, noWait bool) Timeline {
	if build.CreatedAt == nil {
		return Timeline{}
	}

	origin := build.CreatedAt.Time
	now := time.Now()

	var entries []TimelineEntry
	for _, job := range build.Jobs {
		if jobType == "script" && job.Type != "script" {
			continue
		}

		name := job.Name
		if name == "" {
			name = job.Label
		}
		if name == "" {
			name = job.ID
		}

		state := job.State
		if job.SoftFailed && state == "passed" {
			state = "soft_failed"
		}

		entry := TimelineEntry{
			Name:    name,
			State:   state,
			JobType: job.Type,
			JobID:   job.ID,
		}

		// Queue start: prefer RunnableAt, fall back to ScheduledAt, then CreatedAt
		if job.RunnableAt != nil {
			entry.QueueStart = job.RunnableAt.Time.Sub(origin)
		} else if job.ScheduledAt != nil {
			entry.QueueStart = job.ScheduledAt.Time.Sub(origin)
		} else if job.CreatedAt != nil {
			entry.QueueStart = job.CreatedAt.Time.Sub(origin)
		}

		// Execution start
		if job.StartedAt != nil {
			entry.ExecStart = job.StartedAt.Time.Sub(origin)
		} else {
			entry.ExecStart = entry.QueueStart
		}

		// Execution end
		if job.FinishedAt != nil {
			entry.ExecEnd = job.FinishedAt.Time.Sub(origin)
		} else if state == "running" || state == "assigned" {
			entry.ExecEnd = now.Sub(origin)
		} else {
			entry.ExecEnd = entry.ExecStart
		}

		// Clamp negative values
		if entry.QueueStart < 0 {
			entry.QueueStart = 0
		}
		if entry.ExecStart < entry.QueueStart {
			entry.ExecStart = entry.QueueStart
		}
		if entry.ExecEnd < entry.ExecStart {
			entry.ExecEnd = entry.ExecStart
		}

		entry.QueueDur = entry.ExecStart - entry.QueueStart
		entry.ExecDur = entry.ExecEnd - entry.ExecStart
		entry.TotalDur = entry.ExecEnd - entry.QueueStart

		if noWait && entry.TotalDur == 0 {
			continue
		}

		entries = append(entries, entry)
	}

	// Sort entries
	switch sortBy {
	case "name":
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].Name < entries[j].Name
		})
	case "duration":
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].TotalDur > entries[j].TotalDur
		})
	default: // "start"
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].QueueStart != entries[j].QueueStart {
				return entries[i].QueueStart < entries[j].QueueStart
			}
			return entries[i].ExecStart < entries[j].ExecStart
		})
	}

	// Total duration
	var totalDur time.Duration
	if build.FinishedAt != nil {
		totalDur = build.FinishedAt.Time.Sub(origin)
	} else {
		totalDur = now.Sub(origin)
	}
	for _, e := range entries {
		if e.ExecEnd > totalDur {
			totalDur = e.ExecEnd
		}
	}

	orgPipeline := params.Org + "/" + params.Pipeline

	commit := build.Commit
	if len(commit) > 7 {
		commit = commit[:7]
	}

	return Timeline{
		BuildNumber: build.Number,
		OrgPipeline: orgPipeline,
		State:       build.State,
		Branch:      build.Branch,
		Commit:      commit,
		TotalDur:    totalDur,
		Entries:     entries,
	}
}
