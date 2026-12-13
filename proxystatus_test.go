package main

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestParseProxyStatusValid(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{`gw; error=http_request_denied`, []string{"http_request_denied"}},
		{`gw`, []string{""}},
		{`  gw  `, []string{""}},
		{`"Example Proxy"; error=dns_timeout, gw; error=http_request_denied`, []string{"dns_timeout", "http_request_denied"}},
		{`gw;error=http_request_denied;details="a, \"quoted\" ; b"`, []string{"http_request_denied"}},
		{`gw; error=http_response_incomplete; received-status=503`, []string{"http_response_incomplete"}},
		{`gw; cached; hit=?1; ratio=0.5; raw=:aGk=:`, []string{""}},
		{"a,\tb", []string{"", ""}},
		{`*proxy.corp:8080/x; error=destination_ip_prohibited`, []string{"destination_ip_prohibited"}},
		{`gw; error=a; error=http_request_denied`, []string{"http_request_denied"}}, // 같은 키는 마지막 값
	}
	for _, tt := range tests {
		got, err := parseProxyStatus(tt.in)
		if err != nil {
			t.Errorf("parseProxyStatus(%q) error: %v", tt.in, err)
			continue
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("parseProxyStatus(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestParseProxyStatusInvalid(t *testing.T) {
	bad := []string{
		``,
		`   `,
		`gw,`,
		`,gw`,
		`gw error=http_request_denied`,
		`gw; error="http_request_denied"`, // error 값은 token이어야 한다
		`gw; error=`,
		`gw; Error=http_request_denied`, // 키는 소문자만
		`gw;;`,
		`1; error=http_request_denied`, // 멤버는 token 또는 string
		`?1`,
		`(a b); error=http_request_denied`, // 내부 리스트는 지원하지 않는다
		`"unterminated`,
		`"bad \x escape"`,
		`gw; n=1.`,
		`gw; b=?2`,
		`gw; raw=:not base64!:`,
		"gw; details=\"tab\there\"",
	}
	for _, in := range bad {
		if got, err := parseProxyStatus(in); err == nil {
			t.Errorf("parseProxyStatus(%q) = %q, want error", in, got)
		}
	}
}

func TestProxyDenied(t *testing.T) {
	tests := []struct {
		name   string
		values []string
		want   bool
	}{
		{"absent", nil, false},
		{"explicit denial", []string{`gw; error=http_request_denied`}, true},
		{"other error", []string{`gw; error=connection_refused`}, false},
		{"no error param", []string{`gw`}, false},
		{"denial in second line", []string{`cdn`, `gw; error=http_request_denied`}, true},
		{"one broken line spoils all", []string{`gw; error=http_request_denied`, `bad,`}, false},
		{"string, not token", []string{`gw; error="http_request_denied"`}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.Header{}
			for _, v := range tt.values {
				h.Add("Proxy-Status", v)
			}
			if got := proxyDenied(h); got != tt.want {
				t.Errorf("proxyDenied = %v, want %v", got, tt.want)
			}
		})
	}
}

// statusRT는 정해진 상태 코드와 Proxy-Status 헤더로 응답하는 가짜 전송 계층이다.
func statusRT(status int, proxyStatus string) http.RoundTripper {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		h := http.Header{}
		if proxyStatus != "" {
			h.Set("Proxy-Status", proxyStatus)
		}
		return &http.Response{
			StatusCode: status,
			Header:     h,
			Body:       &trackingBody{Reader: strings.NewReader("")},
			Request:    r,
		}, nil
	})
}

func TestHTTPSProbeProxyDenied(t *testing.T) {
	const denied = `gw; error=http_request_denied`
	tests := []struct {
		name        string
		status      int
		proxyStatus string
		want        bool
	}{
		{"403 with denial", 403, denied, true},
		{"503 with denial", 503, denied, true},
		{"403 without header", 403, "", false},
		{"200 with denial conflicts", 200, denied, false},
		{"403 with broken header", 403, `gw; error=`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := httpsProbe(newClient(statusRT(tt.status, tt.proxyStatus)))(context.Background(), "example.com")
			if got.ProxyDenied != tt.want {
				t.Errorf("ProxyDenied = %v, want %v", got.ProxyDenied, tt.want)
			}
		})
	}
}

func TestDiagnoseProxyDenied(t *testing.T) {
	tests := []struct {
		status int
		want   Verdict
	}{
		{403, ProxyDenied},
		{503, ProxyDenied},
		{407, ProxyAuth}, // 407은 여전히 프록시 인증이 우선
	}
	for _, tt := range tests {
		obs := scenario([4]string{"200", "200", "200", "200"}, "")
		obs = append(obs, Observation{Host: "example.com", Target: true, Status: tt.status, ProxyDenied: true})
		d := diagnose(obs)
		if d.Verdict != tt.want {
			t.Errorf("status %d: verdict = %s, want %s", tt.status, d.Verdict, tt.want)
		}
		if d.ExitCode() != exitIssue {
			t.Errorf("status %d: exit = %d, want 1", tt.status, d.ExitCode())
		}
	}
}

func TestRunProxyDeniedDoesNotLeakProxyDetails(t *testing.T) {
	// 프록시 이름과 details에는 사내 정보가 들어 있을 수 있다. 화면에 나오면 안 된다.
	header := `secret-gw.corp.example; error=http_request_denied; details="rule 42 at 10.0.0.1"`
	probe := httpsProbe(newClient(statusRT(403, header)))

	for _, args := range [][]string{{"github.com"}, {"--verbose", "github.com"}, {"--json", "github.com"}} {
		code, out, errOut := runWith(probe, args...)
		if code != exitIssue {
			t.Errorf("%q: exit = %d, want 1", args, code)
		}
		for _, leak := range []string{"secret-gw", "corp.example", "10.0.0.1", "rule 42"} {
			if strings.Contains(out+errOut, leak) {
				t.Errorf("%q: leaked %q:\n%s", args, leak, out)
			}
		}
		if !strings.Contains(out, "PROXY_DENIED") && !strings.Contains(out, "중간 프록시가 정책 또는 설정에 따른 거부를 보고했어요") {
			t.Errorf("%q: proxy denial not reported:\n%s", args, out)
		}
	}
}

// TestRunProxyStatusAcceptance는 05-acceptance.md의 D17~D21을 run부터 끝까지 검증한다.
// 대상(github.com)만 가짜 전송 계층으로 응답하고, 기준 사이트는 모두 200이다.
func TestRunProxyStatusAcceptance(t *testing.T) {
	const denied = `gw; error=http_request_denied`
	tests := []struct {
		id          string
		status      int
		proxyStatus string
		want        Verdict
		wantExit    int
	}{
		{"D17", 403, denied, ProxyDenied, exitIssue},
		{"D18", 503, denied, ProxyDenied, exitIssue},
		{"D19", 407, denied, ProxyAuth, exitIssue},
		{"D20", 200, denied, Reachable, exitOK},
		{"D21", 403, `gw; error=`, AccessDenied, exitIssue},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			target := httpsProbe(newClient(statusRT(tt.status, tt.proxyStatus)))
			probe := func(ctx context.Context, host string) Observation {
				if host == "github.com" {
					return target(ctx, host)
				}
				return Observation{Status: 200}
			}

			code, out, _ := runWith(probe, "--json", "github.com")
			v := decodeOne(t, out)
			if id := v["diagnosis"].(map[string]any)["id"]; id != string(tt.want) {
				t.Errorf("verdict = %v, want %s", id, tt.want)
			}
			if code != tt.wantExit {
				t.Errorf("exit = %d, want %d", code, tt.wantExit)
			}
		})
	}
}
