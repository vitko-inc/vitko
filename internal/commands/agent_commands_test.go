package commands

import (
	"strings"
	"testing"
)

func TestDiagnose(t *testing.T) {
	validate := validator(t)
	h, f := apiHarness(t)
	h.env["VITKO_TOKEN"] = "vitko_pat_env"
	r := h.run("diagnose")
	if r.code != 0 || validate("vitko.runners.diagnose/v1", []byte(r.stdout)) != nil || !strings.Contains(r.stdout, `"cause": "plan_cap"`) {
		t.Fatalf("diagnose json: %d %s %s", r.code, r.stdout, r.stderr)
	}
	if f.requests[len(f.requests)-1] != "GET /v1/orgs/42/diagnose" {
		t.Errorf("requests: %v", f.requests)
	}
	h.terminal = true
	r = h.run("diagnose", "--output", "text")
	for _, want := range []string{"Cause           plan_cap", "Jobs now        2 running, 3 waiting", "Fix             add_credit: https://app.example/billing", "Free minutes    1500 left"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text output lacks %q:\n%s", want, r.stdout)
		}
	}
	delete(h.env, "VITKO_TOKEN")
	if r := h.run("diagnose"); r.code != 3 {
		t.Errorf("signed out: %d %s", r.code, r.stderr)
	}
}

func TestFeedback(t *testing.T) {
	validate := validator(t)
	h, f := apiHarness(t)
	h.env["VITKO_TOKEN"] = "vitko_pat_env"
	r := h.run("feedback", "--category", "cap", "--intent", "run 8 shards", "--problem", "only 2 ran", "--expected", "8", "--workaround", "none", "--blocked", "--run-id", "12345")
	if r.code != 0 || validate("vitko.runners.feedback/v1", []byte(r.stdout)) != nil || !strings.Contains(r.stdout, "0b6f0d6e") {
		t.Fatalf("feedback: %d %s %s", r.code, r.stdout, r.stderr)
	}
	want := map[string]any{"category": "cap", "intent": "run 8 shards", "problem": "only 2 ran", "expected": "8", "workaround": "none", "blocked": true, "run_id": "12345"}
	if len(f.lastBody) != len(want) {
		t.Errorf("body: %v", f.lastBody)
	}
	for k, v := range want {
		if f.lastBody[k] != v {
			t.Errorf("body[%s] = %v, want %v", k, f.lastBody[k], v)
		}
	}
	// Unset flags are sent as empty text and blocked false; no run_id without one.
	if r := h.run("feedback", "--category", "docs", "--problem", "unclear"); r.code != 0 {
		t.Fatalf("minimal: %d %s", r.code, r.stderr)
	}
	if _, ok := f.lastBody["run_id"]; ok || f.lastBody["blocked"] != false || f.lastBody["intent"] != "" {
		t.Errorf("minimal body: %v", f.lastBody)
	}
	// run-id comes from GitHub Actions' environment when not given, only if it is digits.
	h.env["GITHUB_RUN_ID"] = "987"
	h.run("feedback", "--category", "docs", "--problem", "unclear")
	if f.lastBody["run_id"] != "987" {
		t.Errorf("GITHUB_RUN_ID: %v", f.lastBody)
	}
	h.run("feedback", "--category", "docs", "--problem", "unclear", "--run-id", "55")
	if f.lastBody["run_id"] != "55" {
		t.Errorf("--run-id wins: %v", f.lastBody)
	}
	h.env["GITHUB_RUN_ID"] = "not-digits"
	h.run("feedback", "--category", "docs", "--problem", "unclear")
	if _, ok := f.lastBody["run_id"]; ok {
		t.Errorf("odd GITHUB_RUN_ID sent: %v", f.lastBody)
	}
	delete(h.env, "GITHUB_RUN_ID")
	h.terminal = true
	if r := h.run("feedback", "--category", "docs", "--problem", "unclear", "--output", "text"); r.code != 0 || !strings.HasPrefix(r.stdout, "Thanks, the report was received (") {
		t.Errorf("text: %d %q", r.code, r.stdout)
	}
	h.terminal = false

	n := len(f.requests)
	for name, args := range map[string][]string{
		"no category":     {"feedback", "--problem", "x"},
		"bad category":    {"feedback", "--category", "nope", "--problem", "x"},
		"nothing to read": {"feedback", "--category", "cap", "--blocked"},
		"long field":      {"feedback", "--category", "cap", "--problem", strings.Repeat("x", 1001)},
		"bad run id":      {"feedback", "--category", "cap", "--problem", "x", "--run-id", "12a"},
		"unknown field":   {"feedback", "--category", "cap", "--problem", "x", "--severity", "high"},
	} {
		if r := h.run(args...); r.code != 2 {
			t.Errorf("%s: exit %d %s", name, r.code, r.stderr)
		}
	}
	for _, req := range f.requests[n:] {
		if strings.HasPrefix(req, "POST") {
			t.Errorf("invalid input reached the API: %v", f.requests[n:])
		}
	}
	if r := h.run("feedback", "--category", "other", "--problem", "limited"); r.code != 8 || !strings.Contains(r.stderr, `"code": "rate_limited"`) {
		t.Errorf("rate limited: %d %s", r.code, r.stderr)
	}
	delete(h.env, "VITKO_TOKEN")
	if r := h.run("feedback", "--category", "other", "--problem", "x"); r.code != 3 {
		t.Errorf("signed out: %d %s", r.code, r.stderr)
	}
}
