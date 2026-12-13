package main

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// checkKind는 TUI에서 대상 하나를 어떤 방식으로 점검할지 나타낸다.
type checkKind int

const (
	kindHTTPS checkKind = iota // https://<host>/ 에 GET (기존 CLI와 같은 검사)
	kindTCP                    // host:port 에 TCP 연결만 시도
	kindSSH                    // TCP 연결 후 SSH 서버 배너(SSH-2.0-...)까지 확인
)

func (k checkKind) String() string {
	switch k {
	case kindHTTPS:
		return "HTTPS"
	case kindSSH:
		return "SSH"
	default:
		return "TCP"
	}
}

// Endpoint는 TUI 표의 한 줄, 즉 점검 대상 하나다.
type Endpoint struct {
	Group string // 표의 그룹 열: 국내, 글로벌, 개발, 사용자
	Host  string
	Port  string
	Kind  checkKind
	Note  string // 상세 패널에 보여 줄 짧은 설명
}

// Address는 net.Dial에 넘길 "host:port"다. IPv6는 대괄호로 감싼다.
func (e Endpoint) Address() string { return net.JoinHostPort(e.Host, e.Port) }

// Label은 표에 보여 줄 이름이다. HTTPS는 호스트만, 나머지는 포트까지 쓴다.
func (e Endpoint) Label() string {
	if e.Kind == kindHTTPS {
		return e.Host
	}
	return e.Address()
}

const groupDev = "개발"
const groupUser = "사용자"

// defaultEndpoints는 TUI의 기본 점검 목록이다.
// 웹 기준 사이트 4곳은 기존 CLI의 baseline과 같고, 개발 작업에 자주 쓰는 대상을 더했다.
func defaultEndpoints() []Endpoint {
	eps := make([]Endpoint, 0, len(baseline)+5)
	for _, b := range baseline {
		eps = append(eps, Endpoint{Group: b.Group, Host: b.Host, Port: "443", Kind: kindHTTPS, Note: "기준 사이트"})
	}
	return append(eps,
		Endpoint{Group: groupDev, Host: "github.com", Port: "443", Kind: kindHTTPS, Note: "GitHub 웹·HTTPS git"},
		Endpoint{Group: groupDev, Host: "github.com", Port: "22", Kind: kindSSH, Note: "GitHub SSH (git clone git@github.com:…)"},
		Endpoint{Group: groupDev, Host: "ssh.github.com", Port: "443", Kind: kindSSH, Note: "GitHub SSH의 443 포트 우회 경로"},
		Endpoint{Group: groupDev, Host: "gitlab.com", Port: "22", Kind: kindSSH, Note: "GitLab SSH"},
		Endpoint{Group: groupDev, Host: "proxy.golang.org", Port: "443", Kind: kindHTTPS, Note: "Go 모듈 프록시"},
	)
}

// parseEndpoint는 명령줄 인자 하나를 점검 대상으로 바꾼다.
//
//	example.com        → HTTPS 검사
//	example.com:5432   → TCP 연결 검사
//	bastion:22         → SSH 배너 검사 (22번 포트)
//	10.0.0.5:22        → 사내 서버처럼 IP도 허용
//	[2001:db8::1]:22   → IPv6는 대괄호
func parseEndpoint(raw string) (Endpoint, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return Endpoint{}, errors.New("빈 대상은 점검할 수 없어요")
	}
	if strings.Contains(s, "://") || strings.ContainsAny(s, "/?#@") {
		return Endpoint{}, fmt.Errorf("%q: URL 대신 host 또는 host:port로 입력하세요", raw)
	}

	// 포트가 없으면 HTTPS 검사다. 이때는 기존 CLI와 같은 도메인 규칙을 쓴다.
	if !strings.Contains(s, ":") {
		host, err := normalizeHost(s)
		if err != nil {
			return Endpoint{}, fmt.Errorf("%q: %w", raw, err)
		}
		return Endpoint{Group: groupUser, Host: host, Port: "443", Kind: kindHTTPS, Note: "직접 추가한 HTTPS 대상"}, nil
	}

	host, port, err := net.SplitHostPort(s)
	if err != nil {
		return Endpoint{}, fmt.Errorf("%q: host:port 형식이 아니에요 (IPv6는 [주소]:포트)", raw)
	}
	host = strings.TrimSuffix(host, ".")
	if err := validateEndpointHost(host); err != nil {
		return Endpoint{}, fmt.Errorf("%q: %w", raw, err)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return Endpoint{}, fmt.Errorf("%q: 포트는 1~65535 사이 숫자여야 해요", raw)
	}

	ep := Endpoint{Group: groupUser, Host: host, Port: port, Kind: kindTCP, Note: "직접 추가한 TCP 대상"}
	if port == "22" {
		ep.Kind = kindSSH
		ep.Note = "직접 추가한 SSH 대상"
	}
	return ep, nil
}

// validateEndpointHost는 TCP 대상의 호스트를 확인한다.
// 사내 서버를 점검할 수 있도록 IP 주소와 점이 없는 이름(bastion 등)도 허용한다.
func validateEndpointHost(host string) error {
	if net.ParseIP(host) != nil {
		return nil
	}
	if host == "" || len(host) > 253 {
		return errors.New("호스트 이름 길이가 올바르지 않아요")
	}
	for _, label := range strings.Split(host, ".") {
		if err := validateLabel(label); err != nil {
			return err
		}
	}
	return nil
}

// parseEndpoints는 인자 목록을 기본 목록 뒤에 붙인다. 이미 있는 대상은 건너뛴다.
func parseEndpoints(args []string) ([]Endpoint, error) {
	eps := defaultEndpoints()
	seen := make(map[string]bool)
	for _, e := range eps {
		seen[e.Kind.String()+" "+e.Address()] = true
	}
	for _, a := range args {
		ep, err := parseEndpoint(a)
		if err != nil {
			return nil, err
		}
		key := ep.Kind.String() + " " + ep.Address()
		if seen[key] {
			continue
		}
		seen[key] = true
		eps = append(eps, ep)
	}
	return eps, nil
}
