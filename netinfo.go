package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// netInfo는 외부 요청 없이 이 기기에서 읽을 수 있는 네트워크 환경 요약이다.
type netInfo struct {
	Interfaces []string // "en0 192.168.0.10" 형식. 위쪽이 우선
	VPN        []string // VPN으로 보이는 인터페이스 이름 (utun, tun, wg, ppp 등)
	Gateway    string   // 기본 게이트웨이. 확인하지 못하면 빈 문자열
	DNSServers []string // /etc/resolv.conf의 nameserver
	Proxies    []string // "HTTPS_PROXY=http://proxy.corp:3128" (인증 정보 제거)
}

// collectNetInfo는 운영체제에서 네트워크 정보를 모은다. 실패한 항목은 비워 둔다.
func collectNetInfo(ctx context.Context) netInfo {
	var info netInfo
	info.Interfaces, info.VPN = localInterfaces()
	info.Gateway = defaultGateway(ctx)
	if f, err := os.Open("/etc/resolv.conf"); err == nil {
		info.DNSServers = parseResolvConf(f)
		f.Close()
	}
	info.Proxies = proxyEnv(os.Getenv)
	return info
}

// localInterfaces는 켜져 있고 IPv4 주소가 있는 인터페이스를 찾는다.
func localInterfaces() (ifaces, vpn []string) {
	list, err := net.Interfaces()
	if err != nil {
		return nil, nil
	}
	for _, iface := range list {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet) // 타입 단언: net.Addr 인터페이스에서 구체 타입 꺼내기
			if !ok || ipnet.IP.To4() == nil {
				continue
			}
			ifaces = append(ifaces, iface.Name+" "+ipnet.IP.String())
			if looksLikeVPN(iface.Name) {
				vpn = append(vpn, iface.Name)
			}
			break // 인터페이스당 IPv4 하나만 보여 준다
		}
	}
	return ifaces, vpn
}

// looksLikeVPN은 이름으로 VPN 터널 인터페이스를 추정한다. 확정이 아니라 단서다.
func looksLikeVPN(name string) bool {
	for _, prefix := range []string{"utun", "tun", "tap", "wg", "ppp", "ipsec"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// defaultGateway는 운영체제별 방법으로 기본 게이트웨이를 찾는다.
func defaultGateway(ctx context.Context) string {
	switch runtime.GOOS {
	case "linux":
		f, err := os.Open("/proc/net/route")
		if err != nil {
			return ""
		}
		defer f.Close()
		return parseProcNetRoute(f)
	case "darwin":
		ctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "route", "-n", "get", "default").Output()
		if err != nil {
			return ""
		}
		return parseRouteGet(string(out))
	default:
		return ""
	}
}

// parseResolvConf는 "nameserver 1.1.1.1" 줄을 모은다.
func parseResolvConf(r io.Reader) []string {
	var servers []string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && fields[0] == "nameserver" {
			servers = append(servers, fields[1])
		}
	}
	return servers
}

// parseProcNetRoute는 리눅스 /proc/net/route에서 목적지 00000000(기본 경로)의 게이트웨이를 읽는다.
// 주소는 리틀 엔디언 16진수라서 바이트 순서를 뒤집어야 한다. 예: 0100A8C0 → 192.168.0.1
func parseProcNetRoute(r io.Reader) string {
	sc := bufio.NewScanner(r)
	sc.Scan() // 머리글 줄 건너뛰기
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 || fields[1] != "00000000" {
			continue
		}
		b, err := hex.DecodeString(fields[2])
		if err != nil || len(b) != 4 {
			continue
		}
		return net.IPv4(b[3], b[2], b[1], b[0]).String()
	}
	return ""
}

// parseRouteGet은 macOS "route -n get default" 출력의 "gateway: …" 줄을 읽는다.
func parseRouteGet(out string) string {
	for _, line := range strings.Split(out, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok && key == "gateway" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// proxyEnv는 프록시 환경 변수를 읽어 인증 정보를 지운 형태로 돌려준다.
// getenv를 인자로 받아 테스트에서 가짜 환경을 넣을 수 있다.
func proxyEnv(getenv func(string) string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		value := getenv(name)
		upper := strings.ToUpper(name)
		if value == "" || seen[upper] {
			continue
		}
		seen[upper] = true
		if upper == "NO_PROXY" {
			out = append(out, upper+"="+truncate(value, 40))
		} else {
			out = append(out, upper+"="+redactProxy(value))
		}
	}
	return out
}

// redactProxy는 프록시 URL에서 사용자 이름·비밀번호와 경로를 지우고 scheme://host:port만 남긴다.
func redactProxy(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		// "proxy:3128"처럼 scheme 없이 쓴 경우를 한 번 더 시도한다.
		u, err = url.Parse("http://" + raw)
		if err != nil || u.Host == "" {
			return "(설정됨, 형식 확인 불가)"
		}
	}
	return u.Scheme + "://" + u.Host
}
