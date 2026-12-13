package main

import "testing"

func TestParseEndpoint(t *testing.T) {
	tests := []struct {
		in    string
		host  string
		port  string
		kind  checkKind
		label string
	}{
		{"example.com", "example.com", "443", kindHTTPS, "example.com"},
		{" Example.COM. ", "example.com", "443", kindHTTPS, "example.com"},
		{"db.example.com:5432", "db.example.com", "5432", kindTCP, "db.example.com:5432"},
		{"bastion:22", "bastion", "22", kindSSH, "bastion:22"},
		{"10.0.0.5:22", "10.0.0.5", "22", kindSSH, "10.0.0.5:22"},
		{"[2001:db8::1]:22", "2001:db8::1", "22", kindSSH, "[2001:db8::1]:22"},
		{"Bastion.Corp.:2222", "bastion.corp", "2222", kindTCP, "bastion.corp:2222"},
	}
	for _, tt := range tests {
		ep, err := parseEndpoint(tt.in)
		if err != nil {
			t.Errorf("parseEndpoint(%q) error: %v", tt.in, err)
			continue
		}
		if ep.Host != tt.host || ep.Port != tt.port || ep.Kind != tt.kind || ep.Label() != tt.label {
			t.Errorf("parseEndpoint(%q) = %s %s %v %q", tt.in, ep.Host, ep.Port, ep.Kind, ep.Label())
		}
		if ep.Group != groupUser {
			t.Errorf("parseEndpoint(%q).Group = %q, want %q", tt.in, ep.Group, groupUser)
		}
	}
}

func TestParseEndpointInvalid(t *testing.T) {
	bad := []string{
		"", "   ",
		"https://example.com", "example.com/path", "git@github.com:22",
		"example.com:0", "example.com:70000", "example.com:ssh", "example.com:",
		"-bad:22", "a..b:22", "under_score:22",
		"2001:db8::1",     // IPv6는 대괄호가 필요하다
		"localhost",       // 포트 없는 HTTPS 대상은 기존 도메인 규칙을 따른다
		"exa mple.com:22", // 공백
	}
	for _, in := range bad {
		if ep, err := parseEndpoint(in); err == nil {
			t.Errorf("parseEndpoint(%q) = %+v, want error", in, ep)
		}
	}
}

func TestParseEndpointsAppendsAndDeduplicates(t *testing.T) {
	defaults := defaultEndpoints()

	eps, err := parseEndpoints([]string{"github.com:22", "github.com", "db.corp:5432", "db.corp:5432"})
	if err != nil {
		t.Fatal(err)
	}
	// github.com:22와 github.com(HTTPS)은 기본 목록에 있으므로 db.corp:5432 하나만 늘어난다.
	if len(eps) != len(defaults)+1 {
		t.Fatalf("got %d endpoints, want %d", len(eps), len(defaults)+1)
	}
	if last := eps[len(eps)-1]; last.Label() != "db.corp:5432" || last.Kind != kindTCP {
		t.Errorf("last endpoint = %+v", last)
	}

	if _, err := parseEndpoints([]string{"ok.example.com", "bad:99999"}); err == nil {
		t.Error("want error for invalid endpoint")
	}
}

func TestDefaultEndpointsStartWithBaseline(t *testing.T) {
	eps := defaultEndpoints()
	for i, b := range baseline {
		if eps[i].Host != b.Host || eps[i].Group != b.Group || eps[i].Kind != kindHTTPS {
			t.Errorf("endpoint %d = %+v, want baseline %s", i, eps[i], b.Host)
		}
	}
}
