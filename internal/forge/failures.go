package forge

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/eyelock/ynf/internal/facts"
	"github.com/google/go-github/v84/github"
)

// CheckFailure is what the forge says about one failed check. Every text in it was written by
// whatever ran in CI, so it is untrusted: data to show, never facts a decision reads (NFR-5).
type CheckFailure struct {
	Name       string
	Conclusion string
	Link       string
	Summary    string
	// Step is the step that failed, and Log the end of the log up to that failure; both are empty
	// where the forge gives none.
	Step string
	Log  string
	// LogUnreadable is true when the forge has a log for the check and it could not be read.
	LogUnreadable bool
}

const (
	// logWindow is how much of a log's end is kept, in bytes. It is more than a run is shown, so
	// that what is shown is scrubbed before it is cut.
	logWindow = 16 << 10
	// logLineMax cuts one very long log line.
	logLineMax = 8 << 10
	// logReadMax is the largest log read; a longer one counts as unreadable.
	logReadMax = 64 << 20
	logTimeout = time.Minute
)

// actionsApp is the App whose check runs are GitHub Actions jobs, the only ones with a log here.
const actionsApp = "github-actions"

// CheckFailures implements Forge: one result for each of checks, in order. A check run's summary
// and link come from the run, a commit status's from the status, and a GitHub Actions job also
// gives the step that failed and the end of its log. A log that cannot be read is marked, not an
// error.
func (g *GitHub) CheckFailures(ctx context.Context, repo, sha string, checks []facts.Check) ([]CheckFailure, error) {
	o, r := split(repo)
	runs, err := g.checkRuns(ctx, o, r, sha)
	if err != nil {
		return nil, fmt.Errorf("check runs: %w", err)
	}
	statuses, err := g.statuses(ctx, o, r, sha)
	if err != nil {
		return nil, fmt.Errorf("statuses: %w", err)
	}
	used := map[int]bool{} // two workflows may each have a job of one name
	out := make([]CheckFailure, 0, len(checks))
	for _, c := range checks {
		f := CheckFailure{Name: c.Name, Conclusion: c.Conclusion}
		found := false
		for i, cr := range runs {
			if used[i] || cr.GetName() != c.Name || cr.GetApp().GetID() != c.AppID || cr.GetConclusion() != c.Conclusion {
				continue
			}
			used[i], found = true, true
			f.Link = cr.GetHTMLURL()
			if f.Link == "" {
				f.Link = cr.GetDetailsURL()
			}
			f.Summary = strings.TrimSpace(cr.GetOutput().GetTitle() + "\n" + cr.GetOutput().GetSummary())
			if cr.GetApp().GetSlug() == actionsApp {
				g.jobLog(ctx, o, r, jobID(cr), &f)
			}
			break
		}
		if !found {
			for _, s := range statuses {
				if s.GetContext() == c.Name {
					f.Link, f.Summary = s.GetTargetURL(), s.GetDescription()
					break
				}
			}
		}
		out = append(out, f)
	}
	return out, nil
}

var jobURL = regexp.MustCompile(`/job/(\d+)`)

// jobID is the Actions job behind a check run: named in its details URL, else the run's own id.
func jobID(cr *github.CheckRun) int64 {
	if m := jobURL.FindStringSubmatch(cr.GetDetailsURL()); m != nil {
		if id, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			return id
		}
	}
	return cr.GetID()
}

// jobLog adds an Actions job's failed step and the end of its log to f.
func (g *GitHub) jobLog(ctx context.Context, o, r string, id int64, f *CheckFailure) {
	ctx, cancel := context.WithTimeout(ctx, logTimeout)
	defer cancel()
	var from, to time.Time
	job, _, err := g.c.Actions.GetWorkflowJobByID(ctx, o, r, id)
	if err == nil {
		for _, s := range job.Steps {
			if c := s.GetConclusion(); c == "failure" || c == "timed_out" || c == "cancelled" {
				f.Step = s.GetName()
				from, to = s.GetStartedAt().Time, s.GetCompletedAt().Time
				break
			}
		}
	}
	if f.Log, err = g.readLog(ctx, o, r, id, from, to); err != nil {
		f.Log, f.LogUnreadable = "", true
		g.logger().Warn("job log unreadable", "repo", o+"/"+r, "job", id, "status", statusOf(err))
	}
}

// statusOf says how a log read failed without repeating the error, which can hold the log's signed
// download URL.
func statusOf(err error) string {
	var e *github.ErrorResponse
	if errors.As(err, &e) && e.Response != nil {
		return e.Response.Status
	}
	return "no response"
}

func (g *GitHub) readLog(ctx context.Context, o, r string, id int64, from, to time.Time) (string, error) {
	u, _, err := g.c.Actions.GetWorkflowJobLogs(ctx, o, r, id, 1)
	if err != nil {
		return "", err
	}
	// The URL is signed and on another host: it is fetched without ynf's token.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("log download: %s", res.Status)
	}
	return logEnd(res.Body, from, to)
}

var ansi = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")

// logEnd is the end of a job log up to its failure. A job's log holds every step, the clean-up
// after a failure included, so the lines are held to the failed step's time, to the second the
// forge gives (no limit when from or to is zero), and cut after the last error the step printed.
func logEnd(r io.Reader, from, to time.Time) (string, error) {
	var (
		lines  []string
		size   int
		failed string // the window as it was at the latest error line
		read   int
	)
	br := bufio.NewReader(r)
	for {
		line, n, err := readLine(br)
		if read += n; read > logReadMax {
			return "", errors.New("log too long")
		}
		if n > 0 {
			line = strings.TrimPrefix(line, "\ufeff")
			if stamp, rest, ok := strings.Cut(line, " "); ok {
				if at, perr := time.Parse(time.RFC3339Nano, stamp); perr == nil {
					line = rest
					at = at.Truncate(time.Second)
					if !from.IsZero() && at.Before(from) || !to.IsZero() && at.After(to) {
						line = ""
					}
				}
			}
			if line = strings.TrimRight(ansi.ReplaceAllString(line, ""), "\r\n"); line != "" {
				lines, size = append(lines, line), size+len(line)+1
				for size > logWindow && len(lines) > 1 {
					size -= len(lines[0]) + 1
					lines = lines[1:]
				}
				if strings.HasPrefix(line, "##[error]") {
					failed = strings.Join(lines, "\n")
				}
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
	}
	if failed != "" {
		return failed, nil
	}
	return strings.Join(lines, "\n"), nil
}

// readLine reads one line, keeping at most logLineMax bytes of it, and says how many it read.
func readLine(br *bufio.Reader) (string, int, error) {
	var b strings.Builder
	n := 0
	for {
		chunk, err := br.ReadSlice('\n')
		n += len(chunk)
		if room := logLineMax - b.Len(); room > 0 {
			b.Write(chunk[:min(room, len(chunk))])
		}
		if !errors.Is(err, bufio.ErrBufferFull) || n > logReadMax {
			return b.String(), n, err
		}
	}
}
