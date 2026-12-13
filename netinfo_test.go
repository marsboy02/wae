package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseResolvConf(t *testing.T) {
	conf := `# macOS Notice
search corp.example
nameserver 168.126.63.1
nameserver   1.1.1.1
options ndots:1
nameserver
`
	got := parseResolvConf(strings.NewReader(conf))
	want := []string{"168.126.63.1", "1.1.1.1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestParseProcNetRoute(t *testing.T) {
	route := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"eth0\t0000A8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n" +
		"eth0\t00000000\t0100A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n"
	if got := parseProcNetRoute(strings.NewReader(route)); got != "192.168.0.1" {
		t.Errorf("gateway = %q, want 192.168.0.1", got)
	}
	if got := parseProcNetRoute(strings.NewReader("Iface\tDestination\tGateway\n")); got != "" {
		t.Errorf("no default route: got %q", got)
	}
}

func TestParseRouteGet(t *testing.T) {
	out := `   route to: default
destination: default
       mask: default
    gateway: 192.168.0.1
  interface: en0
`
	if got := parseRouteGet(out); got != "192.168.0.1" {
		t.Errorf("gateway = %q", got)
	}
	if got := parseRouteGet("route: writing to routing socket: not in table\n"); got != "" {
		t.Errorf("no default route: got %q", got)
	}
}

func TestRedactProxy(t *testing.T) {
	tests := map[string]string{
		"http://proxy.corp:3128":               "http://proxy.corp:3128",
		"http://alice:s3cret@proxy.corp:3128/": "http://proxy.corp:3128",
		"proxy.corp:3128":                      "http://proxy.corp:3128",
		"alice:s3cret@proxy.corp:8080":         "http://proxy.corp:8080",
		"socks5://10.0.0.1:1080":               "socks5://10.0.0.1:1080",
		"::not a url::":                        "(설정됨, 형식 확인 불가)",
	}
	for in, want := range tests {
		if got := redactProxy(in); got != want {
			t.Errorf("redactProxy(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProxyEnv(t *testing.T) {
	env := map[string]string{
		"https_proxy": "http://bob:pw@proxy.corp:3128",
		"HTTPS_PROXY": "http://other:9999", // 대문자가 먼저 읽히므로 소문자 값은 무시된다
		"NO_PROXY":    "localhost,.corp.example",
	}
	got := proxyEnv(func(k string) string { return env[k] })
	want := []string{"HTTPS_PROXY=http://other:9999", "NO_PROXY=localhost,.corp.example"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	got = proxyEnv(func(k string) string {
		if k == "https_proxy" {
			return "http://bob:pw@proxy.corp:3128"
		}
		return ""
	})
	if len(got) != 1 || strings.Contains(got[0], "pw") || strings.Contains(got[0], "bob") {
		t.Errorf("credentials leaked: %v", got)
	}

	if got := proxyEnv(func(string) string { return "" }); len(got) != 0 {
		t.Errorf("empty env: got %v", got)
	}
}

func TestLooksLikeVPN(t *testing.T) {
	for name, want := range map[string]bool{"utun3": true, "wg0": true, "ppp0": true, "tun0": true, "en0": false, "eth0": false, "bridge0": false} {
		if got := looksLikeVPN(name); got != want {
			t.Errorf("looksLikeVPN(%q) = %v, want %v", name, got, want)
		}
	}
}
