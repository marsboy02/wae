package main

import (
	"strconv"
	"testing"
)

// obsFrom은 "200", "DNS" 같은 짧은 표기로 관측값을 만든다.
func obsFrom(host, group string, target bool, result string) Observation {
	o := Observation{Host: host, Group: group, Target: target}
	if status, err := strconv.Atoi(result); err == nil {
		o.Status = status
	} else {
		o.Failure = result
	}
	return o
}

// scenario는 05-acceptance.md 표의 한 줄을 관측값 슬라이스로 바꾼다.
// target이 빈 문자열이면 대상 미지정이고, 대상은 별도의 다섯 번째 호스트다.
func scenario(base [4]string, target string) []Observation {
	var all []Observation
	for i, b := range baseline {
		all = append(all, obsFrom(b.Host, b.Group, false, base[i]))
	}
	if target != "" {
		all = append(all, obsFrom("example.com", "", true, target))
	}
	return all
}

func TestDiagnoseAcceptanceTable(t *testing.T) {
	ok := [4]string{"200", "200", "200", "200"}
	dns := [4]string{"DNS", "DNS", "DNS", "DNS"}

	tests := []struct {
		id       string
		base     [4]string
		target   string
		want     Verdict
		wantExit int
	}{
		{"D01", [4]string{"200", "302", "200", "204"}, "", Reachable, 0},
		{"D02", ok, "403", AccessDenied, 1},
		{"D03", ok, "407", ProxyAuth, 1},
		{"D04", ok, "503", ServiceError, 1},
		{"D05", ok, "429", HTTPOther, 1},
		{"D06", dns, "DNS", DNSFailure, 1},
		{"D07", [4]string{"TLS", "DNS", "TIMEOUT", "CONNECT"}, "", NoResponse, 1},
		{"D08", ok, "TIMEOUT", TargetFailure, 1},
		{"D09", [4]string{"200", "200", "TIMEOUT", "DNS"}, "200", TargetReachablePartial, 1},
		{"D10", [4]string{"200", "200", "TIMEOUT", "DNS"}, "", Partial, 1},
		{"D11", [4]string{"403", "403", "403", "403"}, "", Partial, 1},
		{"D12", ok, "301", Reachable, 0},
		{"D13", dns, "503", ServiceError, 1},
		{"D14", ok, "TLS", TargetFailure, 1},
		{"D15", ok, "DNS", TargetFailure, 1},
		{"D16", [4]string{"TIMEOUT", "TIMEOUT", "TIMEOUT", "TIMEOUT"}, "TIMEOUT", NoResponse, 1},
	}

	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			d := diagnose(scenario(tt.base, tt.target))
			if d.Verdict != tt.want {
				t.Errorf("verdict = %s, want %s", d.Verdict, tt.want)
			}
			if got := d.ExitCode(); got != tt.wantExit {
				t.Errorf("exit = %d, want %d", got, tt.wantExit)
			}
		})
	}
}

func TestDiagnoseTargetIsBaseline(t *testing.T) {
	// wae www.naver.com: 네이버가 대상이면서 기준이다. 비교군 C는 나머지 3곳이다.
	all := scenario([4]string{"403", "200", "200", "200"}, "")
	all[0].Target = true

	d := diagnose(all)
	if d.Verdict != AccessDenied {
		t.Fatalf("verdict = %s, want %s", d.Verdict, AccessDenied)
	}
	if len(d.Baseline) != 4 || len(d.Others) != 3 {
		t.Errorf("len(B)=%d len(C)=%d, want 4 and 3", len(d.Baseline), len(d.Others))
	}
}
