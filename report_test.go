package main

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// fixedTime은 테스트용 고정 시각이다. 서울 시간대(UTC+9)로 만든다.
var fixedTime = time.Date(2026, 12, 13, 14, 32, 5, 0, time.FixedZone("KST", 9*60*60))

func TestRenderReport(t *testing.T) {
	obs := scenario([4]string{"200", "302", "TIMEOUT", "200"}, "")
	obs = append(obs, Observation{Host: "github.com", Target: true, Status: 403, ProxyDenied: true})

	var buf bytes.Buffer
	if err := renderReport(&buf, diagnose(obs), fixedTime); err != nil {
		t.Fatal(err)
	}

	want := `[연결 문의용 기록] 아래 내용을 복사해 전달하세요.
발생 시각: 2026-12-13 14:32:05 KST (+09:00)
요약: github.com에서 중간 프록시가 정책 또는 설정에 따른 거부를 보고했어요. (PROXY_DENIED)
대상: github.com — HTTP 403 (중간 프록시가 거부를 보고함)
기준 사이트: 4곳 중 3곳 응답, 3곳 연결 성공
  - 국내 www.naver.com: HTTP 200
  - 국내 www.daum.net: HTTP 302
  - 글로벌 www.google.com: TIMEOUT
  - 글로벌 www.cloudflare.com: HTTP 200
확인 범위: 터미널에서 각 사이트의 첫 HTTP 응답까지만 확인했어요 (wae ` + version + `). 브라우저 결과와 다를 수 있고, 거부 주체나 장애 구간은 확인하지 못했어요.
`
	if got := buf.String(); got != want {
		t.Errorf("report mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestRenderReportWithoutTarget(t *testing.T) {
	var buf bytes.Buffer
	if err := renderReport(&buf, diagnose(scenario([4]string{"200", "200", "200", "200"}, "")), fixedTime); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"대상: 지정하지 않음", "4곳 중 4곳 응답, 4곳 연결 성공", "(REACHABLE)"} {
		if !strings.Contains(buf.String(), w) {
			t.Errorf("report missing %q:\n%s", w, buf.String())
		}
	}
}

func TestRunReport(t *testing.T) {
	p := &countingProbe{statuses: map[string]int{"github.com": 403}}
	code, out, errOut := runWith(p.probe, "--report", "github.com")
	if code != exitIssue || errOut != "" {
		t.Fatalf("exit=%d stderr=%q", code, errOut)
	}

	// 기본 세 줄 요약은 그대로 두고, 빈 줄 뒤에 문의용 문구가 붙는다.
	summary, report, ok := strings.Cut(out, "\n\n")
	if !ok {
		t.Fatalf("no blank line between summary and report:\n%s", out)
	}
	if n := strings.Count(summary, "\n"); n != 2 {
		t.Errorf("summary has %d lines, want 3:\n%s", n+1, summary)
	}
	if !strings.HasPrefix(report, "[연결 문의용 기록]") || !strings.Contains(report, "대상: github.com — HTTP 403") {
		t.Errorf("unexpected report:\n%s", report)
	}

	// 옵션 위치는 결과에 영향을 주지 않는다. 발생 시각 줄만 실행마다 달라질 수 있다.
	_, after, _ := runWith(p.probe, "github.com", "--report")
	if withoutTime(out) != withoutTime(after) {
		t.Errorf("--report position changed output")
	}
}

func TestRunReportWithVerboseAndJSON(t *testing.T) {
	p := &countingProbe{}

	_, out, _ := runWith(p.probe, "--verbose", "--report", "github.com")
	table := strings.Index(out, "www.naver.com      HTTP 200")
	report := strings.Index(out, "[연결 문의용 기록]")
	if table < 0 || report < 0 || table > report {
		t.Errorf("want summary, table, then report:\n%s", out)
	}

	_, plain, _ := runWith(p.probe, "--json", "github.com")
	_, withReport, _ := runWith(p.probe, "--json", "--report", "github.com")
	if plain != withReport {
		t.Errorf("--report changed JSON output")
	}
}

func TestRunReportDoesNotLeak(t *testing.T) {
	header := `secret-gw.corp.example; error=http_request_denied; details="rule 42 at 10.0.0.1"`
	probe := httpsProbe(newClient(statusRT(403, header)))

	_, out, _ := runWith(probe, "--report", "github.com")
	for _, leak := range []string{"secret-gw", "corp.example", "10.0.0.1", "rule 42"} {
		if strings.Contains(out, leak) {
			t.Errorf("leaked %q:\n%s", leak, out)
		}
	}
	// 소요 시간은 문의 내용에 필요하지 않으므로 넣지 않는다.
	_, report, _ := strings.Cut(out, "[연결 문의용 기록]")
	if strings.Contains(report, " ms") {
		t.Errorf("report contains elapsed time:\n%s", report)
	}
}

// withoutTime은 실행마다 달라지는 발생 시각 줄을 지운다.
func withoutTime(s string) string {
	var kept []string
	for _, line := range strings.Split(s, "\n") {
		if !strings.HasPrefix(line, "발생 시각:") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}
