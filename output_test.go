package main

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func renderString(t *testing.T, d Diagnosis, verbose bool) string {
	t.Helper()
	var buf bytes.Buffer
	if err := render(&buf, d, verbose); err != nil {
		t.Fatalf("render: %v", err)
	}
	return buf.String()
}

func TestRenderDefaultIsThreeLines(t *testing.T) {
	cases := map[string][]Observation{
		"D01": scenario([4]string{"200", "302", "200", "204"}, ""),
		"D02": scenario([4]string{"200", "200", "200", "200"}, "403"),
		"D06": scenario([4]string{"DNS", "DNS", "DNS", "DNS"}, "DNS"),
		"D08": scenario([4]string{"200", "200", "200", "200"}, "TIMEOUT"),
		"D10": scenario([4]string{"200", "200", "TIMEOUT", "DNS"}, ""),
		"D13": scenario([4]string{"DNS", "DNS", "DNS", "DNS"}, "503"),
	}
	for name, obs := range cases {
		t.Run(name, func(t *testing.T) {
			out := renderString(t, diagnose(obs), false)
			lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			if len(lines) != 3 {
				t.Fatalf("got %d lines, want 3:\n%s", len(lines), out)
			}
			for i, l := range lines {
				if strings.TrimSpace(l) == "" {
					t.Errorf("line %d is empty", i+1)
				}
			}
		})
	}
}

func TestRenderMessages(t *testing.T) {
	tests := []struct {
		name string
		obs  []Observation
		want []string
	}{
		{
			name: "D01 모두 연결",
			obs:  scenario([4]string{"200", "302", "200", "204"}, ""),
			want: []string{"기준 사이트 4곳에 모두 연결됐어요.", "국내 2/2 · 글로벌 2/2"},
		},
		{
			name: "D02 거부 주체 미상",
			obs:  scenario([4]string{"200", "200", "200", "200"}, "403"),
			want: []string{"HTTP 403", "기준 사이트 4/4 응답", "거부 주체 확인 불가"},
		},
		{
			name: "D08 대상 시간 초과",
			obs:  scenario([4]string{"200", "200", "200", "200"}, "TIMEOUT"),
			want: []string{"제한 시간 안에 응답을 받지 못했어요", "대상 연결 시간 초과"},
		},
		{
			// D08과 판정(TARGET_FAILURE)은 같지만 오류 종류에 따라 안내가 달라진다.
			name: "D14 대상 TLS 오류",
			obs:  scenario([4]string{"200", "200", "200", "200"}, "TLS"),
			want: []string{"보안 연결을 확인하지 못했어요", "대상 TLS·인증서 오류", "날짜와 시각"},
		},
		{
			name: "D11 모두 403",
			obs:  scenario([4]string{"403", "403", "403", "403"}, ""),
			want: []string{"모두 접근을 거부했어요", "국내 2/2 · 글로벌 2/2", "성공 0/4", "공통 원인 확인 불가"},
		},
		{
			name: "D13 비교군 실패도 표시",
			obs:  scenario([4]string{"DNS", "DNS", "DNS", "DNS"}, "503"),
			want: []string{"HTTP 503", "기준 사이트 0/4 응답", "기준 사이트 이상 4곳"},
		},
		{
			name: "D16 통신사 장애를 확정하지 않음",
			obs:  scenario([4]string{"TIMEOUT", "TIMEOUT", "TIMEOUT", "TIMEOUT"}, "TIMEOUT"),
			want: []string{"검사한 5곳 모두 응답을 받지 못했어요", "원인 구간 확인 불가"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := renderString(t, diagnose(tt.obs), false)
			for _, w := range tt.want {
				if !strings.Contains(out, w) {
					t.Errorf("output missing %q:\n%s", w, out)
				}
			}
		})
	}
}

func TestRenderVerboseTable(t *testing.T) {
	obs := scenario([4]string{"200", "302", "200", "200"}, "TIMEOUT")
	obs[0].Elapsed = 24 * time.Millisecond

	out := renderString(t, diagnose(obs), true)
	for _, w := range []string{"국내", "글로벌", "대상", "www.naver.com", "example.com", "HTTP 302", "TIMEOUT", "24 ms"} {
		if !strings.Contains(out, w) {
			t.Errorf("verbose output missing %q:\n%s", w, out)
		}
	}
	// 요약 3줄 + 빈 줄 + 표 5줄
	if n := strings.Count(out, "\n"); n != 9 {
		t.Errorf("got %d lines, want 9:\n%s", n, out)
	}
}

func TestPadRight(t *testing.T) {
	// 한글 한 글자는 두 칸으로 센다.
	if got := padRight("국내", 8); got != "국내    " {
		t.Errorf("padRight(국내) = %q", got)
	}
	if got := padRight("글로벌", 8); got != "글로벌  " {
		t.Errorf("padRight(글로벌) = %q", got)
	}
}
