package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	gobuildkite "github.com/buildkite/go-buildkite/v4"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"gopkg.in/yaml.v3"

	"github.com/amrmahdi/bkslow/internal/buildkite"
	"github.com/amrmahdi/bkslow/internal/logparse"
	"github.com/amrmahdi/bkslow/internal/render"
	"github.com/amrmahdi/bkslow/internal/tui"
)

var (
	token          string
	width          int
	nameWidth      int
	sortBy         string
	jobs           string
	hideIdle       bool
	jsonOut        bool
	rawLog         bool
	forceWaterfall bool
	tuiMode        bool
	threshold      time.Duration
	section        string
)

func newRootCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bkslow [flags] <buildkite-url>",
		Short: "Render waterfall charts and analyze job logs from Buildkite builds",
		Long: `Render a waterfall chart or analyze job logs from Buildkite builds.

Mode is auto-detected from the URL:
  - Build URL (no job/step ID)  →  waterfall mode
  - Job URL (#fragment, ?jid=, ?sid=)  →  log analysis mode`,
		Example: `  # Waterfall chart for a build
  bkslow https://buildkite.com/myorg/pipeline/builds/123

  # Sort by duration, hide fast jobs
  bkslow -s duration --threshold 10s https://buildkite.com/myorg/pipeline/builds/123

  # Analyze a specific job's log
  bkslow https://buildkite.com/myorg/pipeline/builds/123#job-id

  # Dump raw log (ANSI-stripped)
  bkslow -r https://buildkite.com/myorg/pipeline/builds/123#job-id

  # JSON output for scripting
  bkslow -j https://buildkite.com/myorg/pipeline/builds/123`,
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE:          run,
	}

	f := cmd.Flags()

	// Authentication
	f.StringVarP(&token, "token", "t", "", "Buildkite API token (or set BUILDKITE_API_TOKEN)")

	// Waterfall mode
	f.StringVarP(&sortBy, "sort", "s", "start", "sort order: start, name, duration")
	f.StringVar(&jobs, "jobs", "script", "job type filter: script, all")
	f.BoolVar(&hideIdle, "hide-idle", false, "hide zero-duration jobs (waiting/blocked/skipped)")
	f.BoolVarP(&jsonOut, "json", "j", false, "output as JSON instead of chart")

	// Log analysis mode
	f.BoolVarP(&rawLog, "raw", "r", false, "dump full log (ANSI-stripped) instead of chart")
	f.BoolVar(&forceWaterfall, "waterfall", false, "force waterfall mode even when job ID is present")
	f.StringVar(&section, "section", "", "drill into a matching group section by name (substring match)")

	// Interactive
	f.BoolVarP(&tuiMode, "tui", "i", false, "interactive TUI mode with keyboard navigation")

	// Display
	f.IntVarP(&width, "width", "w", 0, "terminal width override (default: auto-detect)")
	f.IntVar(&nameWidth, "name-width", 40, "max name column width")
	f.DurationVar(&threshold, "threshold", 0, "hide entries shorter than this (e.g. 5s, 1m)")

	cmd.SetHelpFunc(groupedHelp)

	return cmd
}

// groupedHelp renders flag help organized by category.
func groupedHelp(cmd *cobra.Command, _ []string) {
	fmt.Println(cmd.Long)
	fmt.Printf("\nUsage:\n  %s\n", cmd.UseLine())
	fmt.Printf("\nExamples:\n%s\n", cmd.Example)

	groups := []struct {
		heading string
		flags   []string
	}{
		{"Authentication", []string{"token"}},
		{"Waterfall mode", []string{"sort", "jobs", "hide-idle", "json"}},
		{"Log analysis mode", []string{"raw", "waterfall", "section"}},
		{"Interactive", []string{"tui"}},
		{"Display", []string{"width", "name-width", "threshold"}},
	}

	for _, g := range groups {
		fs := pflag.NewFlagSet("", pflag.ContinueOnError)
		for _, name := range g.flags {
			if f := cmd.Flags().Lookup(name); f != nil {
				fs.AddFlag(f)
			}
		}
		usage := strings.TrimRight(fs.FlagUsagesWrapped(80), "\n")
		if usage != "" {
			fmt.Printf("\n%s:\n%s\n", g.heading, usage)
		}
	}
	fmt.Println()
}

func main() {
	if err := newRootCmd().Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run(cmd *cobra.Command, args []string) error {
	params, err := buildkite.ParseBuildURL(args[0])
	if err != nil {
		return err
	}

	apiToken := resolveToken(token, params.Org)
	if apiToken == "" {
		return fmt.Errorf("no API token found\nSet --token flag, BUILDKITE_API_TOKEN env var, or run: bk configure")
	}

	if tuiMode {
		return tui.Run(apiToken, params)
	}

	// Resolve step ID to job ID if needed (sid -> find matching job in build)
	if params.JobID == "" && params.StepID != "" {
		build, err := buildkite.FetchBuild(apiToken, params)
		if err != nil {
			return err
		}
		for _, j := range build.Jobs {
			if j.Step != nil && j.Step.ID == params.StepID {
				params.JobID = j.ID
				break
			}
		}
		if params.JobID == "" {
			return fmt.Errorf("no job found for step ID %s", params.StepID)
		}
	}

	// Mode dispatch: log analysis if job ID present and not forced to waterfall
	if params.JobID != "" && !forceWaterfall {
		return runLogMode(apiToken, params)
	}

	build, err := buildkite.FetchBuild(apiToken, params)
	if err != nil {
		return err
	}

	tl := buildkite.BuildTimeline(build, params, jobs, sortBy, hideIdle)

	if jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(tl)
	}

	termWidth := width
	if termWidth == 0 {
		termWidth = render.GetTermWidth()
	}

	fmt.Print(render.RenderWaterfall(tl, termWidth, nameWidth))
	return nil
}

func runLogMode(apiToken string, params buildkite.BuildParams) error {
	jobLog, err := buildkite.FetchJobLog(apiToken, params)
	if err != nil {
		return err
	}

	// Raw mode: strip ANSI and dump
	if rawLog {
		fmt.Print(render.RenderRawLog(jobLog.Content))
		return nil
	}

	// Fetch build metadata for the header
	build, err := buildkite.FetchBuild(apiToken, params)
	if err != nil {
		return err
	}

	// Find the matching job in the build
	var matchedJob gobuildkite.Job
	for _, j := range build.Jobs {
		if j.ID == params.JobID {
			matchedJob = j
			break
		}
	}

	tl := buildkite.BuildTimeline(build, params, "all", "start", false)
	analysis := logparse.AnalyzeLog(jobLog, matchedJob)

	// Drill into a specific section if --section is set
	if section != "" {
		lines := strings.Split(jobLog.Content, "\n")
		var found *logparse.LogSection
		needle := strings.ToLower(section)
		for i := range analysis.Sections {
			if strings.Contains(strings.ToLower(analysis.Sections[i].Name), needle) {
				found = &analysis.Sections[i]
				break
			}
		}
		if found == nil {
			fmt.Fprintf(os.Stderr, "No section matching %q. Available sections:\n", section)
			for _, s := range analysis.Sections {
				fmt.Fprintf(os.Stderr, "  - %s\n", s.Name)
			}
			return fmt.Errorf("section %q not found", section)
		}

		startLine := found.StartLine
		endLine := found.EndLine
		if startLine < 0 {
			startLine = 0
		}
		if endLine > len(lines) {
			endLine = len(lines)
		}
		if startLine >= endLine {
			startLine = 0
			endLine = len(lines)
		}

		sectionLines := lines[startLine:endLine]
		subAnalysis := logparse.AnalyzeSectionLines(sectionLines, found.Name, matchedJob.State, matchedJob)
		if subAnalysis != nil && len(subAnalysis.Sections) >= 2 {
			analysis = subAnalysis
		} else {
			// Section isn't expandable — show it as a single-entry analysis
			analysis = &logparse.LogAnalysis{
				JobName:  found.Name,
				JobState: matchedJob.State,
				Sections: []logparse.LogSection{*found},
				TotalDur: found.Duration,
			}
		}
	}

	// Filter sections by minimum duration
	if threshold > 0 {
		var filtered []logparse.LogSection
		for _, s := range analysis.Sections {
			if s.Duration >= threshold {
				filtered = append(filtered, s)
			}
		}
		analysis.Sections = filtered
	}

	termWidth := width
	if termWidth == 0 {
		termWidth = render.GetTermWidth()
	}

	fmt.Print(render.RenderLogAnalysis(analysis, tl, termWidth))
	return nil
}

// resolveToken returns an API token from (in priority order):
// 1. the --token flag value
// 2. BUILDKITE_API_TOKEN env var
// 3. ~/.config/bk.yaml (Buildkite CLI config, matched by org slug)
func resolveToken(flagToken, org string) string {
	if flagToken != "" {
		return flagToken
	}
	if t := os.Getenv("BUILDKITE_API_TOKEN"); t != "" {
		return t
	}
	return readBKConfig(org)
}

// readBKConfig reads the API token for the given org from ~/.config/bk.yaml.
// Falls back to the selected_org's token if org doesn't match or is empty.
func readBKConfig(org string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(home, ".config", "bk.yaml"))
	if err != nil {
		return ""
	}

	// Structure:
	//   selected_org: myorg
	//   organizations:
	//     myorg:
	//       api_token: tok_xxx
	var cfg struct {
		SelectedOrg   string `yaml:"selected_org"`
		Organizations map[string]struct {
			APIToken string `yaml:"api_token"`
		} `yaml:"organizations"`
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return ""
	}

	// Prefer token for the requested org, fall back to selected_org
	if o, ok := cfg.Organizations[org]; ok && o.APIToken != "" {
		return o.APIToken
	}
	if o, ok := cfg.Organizations[cfg.SelectedOrg]; ok && o.APIToken != "" {
		return o.APIToken
	}
	return ""
}
