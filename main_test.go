package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// countingProbe는 요청 횟수를 세고, statuses에 있는 상태 코드(없으면 200)를 돌려준다.
type countingProbe struct {
	mu       sync.Mutex
	calls    []string
	statuses map[string]int
}

func (p *countingProbe) probe(ctx context.Context, host string) Observation {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, host)
	status := 200
	if s, ok := p.statuses[host]; ok {
		status = s
	}
	return Observation{Host: host, Status: status}
}

func runWith(p Probe, args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut, p)
	return code, out.String(), errOut.String()
}

func TestRunRequestCount(t *testing.T) {
	tests := []struct {
		args []string
		want int
	}{
		{nil, 4},
		{[]string{"github.com"}, 5},
		{[]string{"WWW.NAVER.COM."}, 4}, // 정규화 후 기준 사이트와 같으므로 중복 요청하지 않는다
	}
	for _, tt := range tests {
		p := &countingProbe{}
		runWith(p.probe, tt.args...)
		if len(p.calls) != tt.want {
			t.Errorf("args %v: %d requests, want %d", tt.args, len(p.calls), tt.want)
		}
	}
}

func TestRunBaselineTargetAccessDenied(t *testing.T) {
	p := &countingProbe{statuses: map[string]int{"www.naver.com": 403}}
	code, out, _ := runWith(p.probe, "WWW.NAVER.COM.")

	if code != exitIssue {
		t.Errorf("exit = %d, want 1", code)
	}
	for _, w := range []string{"www.naver.com에서 접근 거부", "3/3"} {
		if !strings.Contains(out, w) {
			t.Errorf("output missing %q:\n%s", w, out)
		}
	}
}

func TestRunReachable(t *testing.T) {
	p := &countingProbe{}
	code, out, errOut := runWith(p.probe)
	if code != exitOK || errOut != "" {
		t.Errorf("exit=%d stderr=%q", code, errOut)
	}
	if !strings.HasPrefix(out, "기준 사이트 4곳에 모두 연결됐어요.") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestRunVerbosePositionDoesNotMatter(t *testing.T) {
	p := &countingProbe{}
	_, before, _ := runWith(p.probe, "--verbose", "github.com")
	_, after, _ := runWith(p.probe, "github.com", "--verbose")
	_, twice, _ := runWith(p.probe, "--verbose", "github.com", "--verbose")

	if before != after || before != twice {
		t.Errorf("outputs differ:\n%s\n---\n%s\n---\n%s", before, after, twice)
	}
	if !strings.Contains(before, "github.com") || !strings.Contains(before, " ms") {
		t.Errorf("verbose table missing:\n%s", before)
	}
}

func TestRunUsageErrors(t *testing.T) {
	bad := [][]string{
		{"https://github.com"},
		{"github.com/path"},
		{"github.com:443"},
		{"1.1.1.1"},
		{"[::1]"},
		{"::1"},
		{""},
		{"   "},
		{"localhost"},
		{"*.example.com"},
		{"user@example.com"},
		{"github.com?q=1"},
		{"-bad-.com"},
		{"example.123"},
		{"exa_mple.com"},
		{"naver.com.."},
		{"한국.kr"},
		{strings.Repeat("a", 64) + ".com"},
		{"github.com", "naver.com"},
		{"--json"},
		{"-v"},
		{"--verbose", "--unknown"},
	}
	for _, args := range bad {
		p := &countingProbe{}
		code, out, errOut := runWith(p.probe, args...)
		if code != exitUsage {
			t.Errorf("%q: exit = %d, want 2", args, code)
		}
		if len(p.calls) != 0 {
			t.Errorf("%q: sent %d requests, want 0", args, len(p.calls))
		}
		if out != "" || errOut == "" {
			t.Errorf("%q: stdout=%q stderr=%q, want message only on stderr", args, out, errOut)
		}
	}
}

func TestRunHelp(t *testing.T) {
	// 도움말은 잘못된 인자보다 우선한다.
	for _, args := range [][]string{{"--help"}, {"-h"}, {"https://bad", "--help"}, {"--json", "-h"}} {
		p := &countingProbe{}
		code, out, errOut := runWith(p.probe, args...)
		if code != exitOK || len(p.calls) != 0 || errOut != "" {
			t.Errorf("%q: exit=%d calls=%d stderr=%q", args, code, len(p.calls), errOut)
		}
		if !strings.Contains(out, "사용법") {
			t.Errorf("%q: help text missing", args)
		}
	}
}

func TestNormalizeHost(t *testing.T) {
	tests := map[string]string{
		"github.com":        "github.com",
		"  GitHub.COM  ":    "github.com",
		"www.naver.com.":    "www.naver.com",
		"a-b.example.co.kr": "a-b.example.co.kr",
		"123.example.com":   "123.example.com",
		"xn--3e0b707e.kr":   "xn--3e0b707e.kr", // ASCII로 표기한 국제화 도메인
	}
	for in, want := range tests {
		got, err := normalizeHost(in)
		if err != nil || got != want {
			t.Errorf("normalizeHost(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestRunDoesNotLeakRawErrors(t *testing.T) {
	// 원시 오류에 인증 정보가 들어 있어도 화면에는 분류 결과만 나와야 한다.
	const secret = "hunter2-secret"
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("proxyconnect tcp: http://admin:" + secret + "@proxy.local:3128")
	})
	probe := httpsProbe(newClient(rt))

	for _, args := range [][]string{{"github.com"}, {"--verbose", "github.com"}} {
		_, out, errOut := runWith(probe, args...)
		if strings.Contains(out+errOut, secret) || strings.Contains(out+errOut, "proxy.local") {
			t.Errorf("%q: raw error leaked:\n%s%s", args, out, errOut)
		}
		if !strings.Contains(out, "검사한 5곳 모두 응답을 받지 못했어요") {
			t.Errorf("%q: unexpected output:\n%s", args, out)
		}
	}
}
