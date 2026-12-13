package main

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

// decodeOne은 out에 JSON 값이 정확히 하나만 있는지 확인하고 map으로 돌려준다.
func decodeOne(t *testing.T, out string) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(out))
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		t.Fatalf("stdout has more than one JSON value:\n%s", out)
	}
	return v
}

func TestRunJSONSchema(t *testing.T) {
	p := &countingProbe{statuses: map[string]int{"github.com": 403}}
	code, out, errOut := runWith(p.probe, "--json", "github.com")
	if code != exitIssue || errOut != "" {
		t.Fatalf("exit=%d stderr=%q", code, errOut)
	}

	v := decodeOne(t, out)
	for _, key := range []string{"schema_version", "tool", "target", "observations", "diagnosis", "evidence", "next_action"} {
		if _, ok := v[key]; !ok {
			t.Errorf("missing key %q", key)
		}
	}
	if v["schema_version"] != float64(jsonSchemaVersion) || v["target"] != "github.com" {
		t.Errorf("schema_version=%v target=%v", v["schema_version"], v["target"])
	}

	diag := v["diagnosis"].(map[string]any)
	if diag["id"] != string(AccessDenied) || diag["exit_code"] != float64(code) {
		t.Errorf("diagnosis = %v, want id ACCESS_DENIED and exit_code %d", diag, code)
	}

	obs := v["observations"].([]any)
	if len(obs) != 5 {
		t.Fatalf("got %d observations, want 5", len(obs))
	}
	last := obs[4].(map[string]any)
	if last["group"] != "target" || last["target"] != true || last["status"] != float64(403) || last["failure"] != nil {
		t.Errorf("target observation = %v", last)
	}
	first := obs[0].(map[string]any)
	if first["group"] != "domestic" || first["host"] != "www.naver.com" {
		t.Errorf("first observation = %v", first)
	}
}

func TestRunJSONNoTargetAndFailures(t *testing.T) {
	probe := func(ctx context.Context, host string) Observation { return Observation{Failure: failDNS} }
	code, out, _ := runWith(probe, "--json")

	v := decodeOne(t, out)
	if v["target"] != nil {
		t.Errorf("target = %v, want null", v["target"])
	}
	for _, o := range v["observations"].([]any) {
		m := o.(map[string]any)
		if m["status"] != nil || m["failure"] != "DNS" {
			t.Errorf("observation = %v, want status null and failure DNS", m)
		}
	}
	if v["diagnosis"].(map[string]any)["id"] != string(DNSFailure) || code != exitIssue {
		t.Errorf("diagnosis = %v, exit = %d", v["diagnosis"], code)
	}
}

func TestRunJSONIgnoresVerbose(t *testing.T) {
	p := &countingProbe{}
	_, plain, _ := runWith(p.probe, "--json", "github.com")
	_, verbose, _ := runWith(p.probe, "github.com", "--verbose", "--json")
	if plain != verbose {
		t.Errorf("--verbose changed JSON output:\n%s\n---\n%s", plain, verbose)
	}
}

func TestRunJSONUsageErrorStaysOnStderr(t *testing.T) {
	p := &countingProbe{}
	code, out, errOut := runWith(p.probe, "--json", "https://github.com")
	if code != exitUsage || out != "" || errOut == "" || len(p.calls) != 0 {
		t.Errorf("exit=%d stdout=%q stderr=%q calls=%d", code, out, errOut, len(p.calls))
	}
}
