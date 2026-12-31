package commands

// `vitko diagnose` and `vitko feedback`: why jobs are waiting and what to do
// about it, and a structured report of a problem you hit. Both are short,
// synchronous and meant for coding agents as well as people.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/vitko-inc/vitko/internal/api"
	"github.com/vitko-inc/vitko/internal/cli"
)

var feedbackCategories = []string{"cap", "spend", "error", "slow", "docs", "other"}

const feedbackFieldMax = 1000

var runIDRe = regexp.MustCompile(`^[0-9]{1,20}$`)

// AgentCommands are `diagnose` and `feedback`.
func AgentCommands(env Env) []*cli.Command {
	return []*cli.Command{diagnoseCmd(env), feedbackCmd(env)}
}

func diagnoseCmd(env Env) *cli.Command {
	cmd := orgCommand(env, []string{"diagnose"}, "Say why jobs are waiting, and what to do about it.",
		"Reads the organization's current state (plan, jobs at once, spend, jobs running and waiting) and names the cause. Read-only. "+
			"The cause is one of none, paused, service (a fault on Vitko's side: don't change your plan), spend_limit, billing, plan_cap or other.",
		nil, nil, "vitko.runners.diagnose/v1", nil,
		func(ctx context.Context, c *api.Client, org string, _ *cli.Ctx) (any, error) {
			return c.Do(ctx, api.Request{Method: http.MethodGet, Path: "/v1/orgs/" + org + "/diagnose"})
		})
	cmd.Examples = []string{"vitko diagnose", "vitko diagnose --org acme --output json"}
	cmd.Text = func(_ *cli.Ctx, w io.Writer, v any) error {
		d := raw(v)
		sub := func(k string) map[string]any { m, _ := d[k].(map[string]any); return m }
		fmt.Fprintf(w, "Cause           %s\n", causeText(str(d["cause"])))
		fmt.Fprintf(w, "Plan            %s\n", str(sub("plan")["tier"]))
		conc, jobs := sub("concurrency"), sub("jobs")
		fmt.Fprintf(w, "Jobs at once    %s (free plan %s, with credit %s)\n", str(conc["current"]), str(conc["free_tier"]), str(conc["paid"]))
		fmt.Fprintf(w, "Jobs now        %s running, %s waiting\n", str(jobs["running"]), str(jobs["waiting"]))
		capInfo := sub("cap")
		fmt.Fprintf(w, "At the cap      %s\n", str(capInfo["at_cap"]))
		if faults := joinList(capInfo["fault_reasons"]); faults != "-" {
			fmt.Fprintf(w, "Faults          %s\n", faults)
		}
		spend := sub("spend")
		fmt.Fprintf(w, "Spend           %s used this month, limit %s\n", usdMicros(spend["used_micros"]), usdMicros(spend["limit_micros"]))
		if spend["free_minutes_left"] != nil {
			fmt.Fprintf(w, "Free minutes    %s left\n", str(spend["free_minutes_left"]))
		}
		if un := joinList(d["unavailable"]); un != "-" {
			fmt.Fprintf(w, "Not readable    %s\n", un)
		}
		fixes, _ := d["fix"].([]any)
		for _, f := range fixes {
			fm, _ := f.(map[string]any)
			fmt.Fprintf(w, "Fix             %s: %s\n", str(fm["code"]), str(fm["url"]))
		}
		return nil
	}
	return cmd
}

func causeText(code string) string {
	switch code {
	case "none":
		return "none (nothing is holding jobs back)"
	case "paused":
		return "paused (new jobs wait until the organization is resumed)"
	case "service":
		return "service (a fault on Vitko's side; changing your plan won't help)"
	case "spend_limit":
		return "spend_limit (the monthly spend limit is reached)"
	case "billing":
		return "billing (credit or a payment method is needed)"
	case "plan_cap":
		return "plan_cap (the plan's limit on jobs at once is reached)"
	case "other":
		return "other (waiting for a reason that isn't your plan)"
	}
	return code
}

func feedbackCmd(env Env) *cli.Command {
	text := func(name, summary string) cli.Flag {
		return cli.Flag{Name: name, Type: cli.TypeString, Placeholder: "TEXT", Summary: summary + " Up to 1000 characters."}
	}
	cmd := orgCommand(env, []string{"feedback"}, "Send a short report about a problem you hit.",
		"Sends one structured report to Vitko about something that got in your way. Give an --intent or a --problem. "+
			"Don't include secrets: they are removed on the server, but leave them out. The report is not echoed back. "+
			"There is a small limit per caller and per organization; when it is reached the command exits 8 and you can try later. "+
			"Inside a GitHub Actions job --run-id defaults to GITHUB_RUN_ID.",
		[]cli.Flag{
			{Name: "category", Type: cli.TypeString, Enum: feedbackCategories, Placeholder: "CATEGORY", Summary: "What it is about: cap (jobs at once), spend, error, slow, docs or other."},
			text("intent", "What you were trying to do."),
			text("problem", "What went wrong."),
			text("expected", "What you expected to happen."),
			text("workaround", "What you did instead, if anything."),
			{Name: "blocked", Type: cli.TypeBool, Summary: "Say that this stopped you from getting your work done."},
			{Name: "run-id", Type: cli.TypeString, Placeholder: "ID", Summary: "The GitHub Actions run it is about (digits). Default in Actions: GITHUB_RUN_ID."},
		}, nil, "vitko.runners.feedback/v1", []string{"usage", "input_required", "rate_limited", "invalid_feedback"},
		func(ctx context.Context, c *api.Client, org string, cx *cli.Ctx) (any, error) {
			body, err := feedbackBody(env, cx)
			if err != nil {
				return nil, err
			}
			doc, err := c.Do(ctx, api.Request{Method: http.MethodPost, Path: "/v1/orgs/" + org + "/feedback", Body: body})
			if err != nil {
				return nil, err
			}
			out := map[string]any{"schema": "vitko.runners.feedback/v1", "received": true}
			if m := raw(doc); m["id"] != nil {
				out["id"] = m["id"]
			}
			return out, nil
		})
	cmd.Mutates, cmd.NoDryRun, cmd.Idempotent = true, true, false
	cmd.Examples = []string{
		`vitko feedback --category cap --intent "run 8 test shards at once" --problem "only 2 jobs ran at a time" --expected "8 jobs at once" --blocked`,
		`vitko feedback --category docs --problem "the limits page doesn't say how to raise the cap" --output json`,
	}
	cmd.Text = func(_ *cli.Ctx, w io.Writer, v any) error {
		d, _ := v.(map[string]any)
		if id := str(d["id"]); id != "-" {
			_, err := fmt.Fprintf(w, "Thanks, the report was received (%s).\n", id)
			return err
		}
		_, err := fmt.Fprintln(w, "Thanks, the report was received.")
		return err
	}
	return cmd
}

// feedbackBody checks the flags the way the API will, so a mistake is a
// usage error before anything is sent.
func feedbackBody(env Env, cx *cli.Ctx) (map[string]any, error) {
	category := cx.String("category")
	if category == "" {
		return nil, cli.Errf("input_required", "Say what the report is about with --category (%s).", strings.Join(feedbackCategories, ", "))
	}
	body := map[string]any{"category": category, "blocked": cx.Bool("blocked")}
	for _, k := range []string{"intent", "problem", "expected", "workaround"} {
		v := cx.String(k)
		if utf8.RuneCountInString(v) > feedbackFieldMax {
			return nil, cli.Errf("usage", "--%s is over %d characters.", k, feedbackFieldMax)
		}
		body[k] = v
	}
	if strings.TrimSpace(cx.String("intent")) == "" && strings.TrimSpace(cx.String("problem")) == "" {
		return nil, cli.Errf("input_required", "Give an --intent or a --problem.")
	}
	runID := strings.TrimSpace(cx.String("run-id"))
	if !cx.IsSet("run-id") {
		// Only a well-formed value is taken from the environment; anything else is ignored.
		if v := strings.TrimSpace(env.Getenv("GITHUB_RUN_ID")); runIDRe.MatchString(v) {
			runID = v
		}
	} else if !runIDRe.MatchString(runID) {
		return nil, cli.Errf("usage", "--run-id %q must be digits only (up to 20).", runID)
	}
	if runID != "" {
		body["run_id"] = runID
	}
	return body, nil
}
