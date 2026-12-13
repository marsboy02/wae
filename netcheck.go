package main

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"time"
)

// failNotSSH는 TCP 연결은 됐지만 상대가 SSH 배너를 보내지 않았다는 뜻이다.
const failNotSSH = "NOT_SSH"

// 점검이 실패한 단계. 상세 패널에서 "어디까지 됐는지"를 보여 줄 때 쓴다.
const (
	stageDNS     = "DNS"
	stageConnect = "연결"
	stageBanner  = "SSH 배너"
	stageHTTPS   = "HTTPS"
)

// CheckResult는 Endpoint 하나를 한 번 점검한 결과다.
type CheckResult struct {
	Addrs   []string      // DNS로 찾은 주소. IP를 직접 입력했으면 그 IP
	DNSTime time.Duration // DNS 조회 시간. IP를 직접 입력했으면 0
	DNSErr  string        // DNS 조회 실패 종류 (HTTPS는 프록시 때문에 실패해도 계속 진행)

	Status      int    // HTTPS 상태 코드. 응답이 없거나 HTTPS가 아니면 0
	ProxyDenied bool   // HTTPS 응답에 명시적 프록시 거부 보고가 있었는지
	Banner      string // SSH 서버가 보낸 첫 줄 (예: SSH-2.0-babeld-…)

	AnyStatus bool // Endpoint.AnyStatus를 옮겨 둔 값. State가 참고한다
	Expect    int  // Endpoint.Expect를 옮겨 둔 값. 0이 아니면 이 상태 코드만 성공

	Failure string        // 실패 종류. 성공이면 빈 문자열
	Stage   string        // 실패한 단계
	Elapsed time.Duration // DNS 이후 연결(또는 HTTPS 첫 응답)까지 걸린 시간
}

// rowState는 표에서 색과 기호로 보여 줄 상태다.
type rowState int

const (
	statePending rowState = iota // 아직 결과 없음
	stateOK                      // 연결 성공
	stateWarn                    // HTTP 응답은 받았지만 2xx·3xx가 아님
	stateFail                    // 연결 실패
)

// State는 결과를 세 가지 상태로 요약한다.
func (r CheckResult) State() rowState {
	switch {
	case r.Failure != "":
		return stateFail
	case r.Expect != 0:
		if r.Status == r.Expect {
			return stateOK
		}
		return stateWarn
	case r.Status != 0 && !r.AnyStatus && (r.Status < 200 || r.Status >= 400):
		return stateWarn
	default:
		return stateOK
	}
}

// checker는 점검에 필요한 네트워크 함수를 묶어 둔다.
// 필드가 함수라서 테스트에서 가짜 DNS나 가짜 HTTPS로 바꿔 끼울 수 있다.
type checker struct {
	lookup func(ctx context.Context, host string) ([]string, error)
	dial   func(ctx context.Context, network, addr string) (net.Conn, error)
	get    func(ctx context.Context, rawURL string) Observation // HTTP·HTTPS 공용
}

func newChecker() checker {
	var d net.Dialer
	return checker{
		lookup: net.DefaultResolver.LookupHost,
		dial:   d.DialContext,
		get:    urlProbe(newClient(nil)),
	}
}

// check는 DNS → (HTTPS | TCP 연결 → SSH 배너) 순서로 대상을 점검한다.
func (c checker) check(ctx context.Context, e Endpoint) CheckResult {
	r := CheckResult{AnyStatus: e.AnyStatus, Expect: e.Expect}

	// 1단계: DNS. IP를 직접 입력했으면 건너뛴다.
	if net.ParseIP(e.Host) != nil {
		r.Addrs = []string{e.Host}
	} else {
		start := time.Now()
		addrs, err := c.lookup(ctx, e.Host)
		r.DNSTime = time.Since(start)
		if err != nil {
			r.DNSErr = classifyError(err)
			// HTTP·HTTPS는 프록시가 대신 이름을 찾을 수 있으므로 계속 진행한다.
			// TCP·SSH는 직접 연결하므로 이름을 모르면 더 진행할 수 없다.
			if !e.isWeb() {
				r.Failure, r.Stage = r.DNSErr, stageDNS
				return r
			}
		}
		r.Addrs = addrs
	}

	// 2단계: 종류별 점검
	if e.isWeb() {
		obs := c.get(ctx, e.URL())
		r.Status, r.ProxyDenied, r.Elapsed = obs.Status, obs.ProxyDenied, obs.Elapsed
		if obs.Failure != "" {
			r.Failure, r.Stage = obs.Failure, stageHTTPS
		}
		return r
	}

	start := time.Now()
	conn, err := c.dial(ctx, "tcp", e.Address())
	r.Elapsed = time.Since(start)
	if err != nil {
		r.Failure, r.Stage = classifyError(err), stageConnect
		return r
	}
	defer conn.Close()

	if e.Kind == kindSSH {
		banner, err := readSSHBanner(ctx, conn)
		r.Banner = banner
		if err != nil {
			r.Failure, r.Stage = err.Error(), stageBanner
		}
	}
	return r
}

// errNotSSH와 errBannerTimeout은 readSSHBanner의 실패 종류다.
// Error()가 곧 화면에 쓰는 실패 코드라서 CheckResult.Failure에 그대로 넣는다.
var (
	errNotSSH        = errors.New(failNotSSH)
	errBannerTimeout = errors.New(failTimeout)
)

// readSSHBanner는 SSH 서버가 연결 직후 보내는 "SSH-2.0-…" 줄을 읽는다.
// RFC 4253에 따라 배너 앞에 다른 줄이 올 수 있으므로 몇 줄까지는 건너뛴다.
// 인증은 하지 않고, 우리 쪽에서는 아무것도 보내지 않는다.
func readSSHBanner(ctx context.Context, conn net.Conn) (string, error) {
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetReadDeadline(deadline) // ctx 기한을 소켓 읽기 기한으로 옮긴다
	}

	reader := bufio.NewReaderSize(conn, 512)
	gotOther := false // SSH가 아닌 내용을 받았는지
	for range 5 {
		line, err := reader.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(line, "SSH-") {
			return truncate(line, 60), nil
		}
		if line != "" {
			gotOther = true
		}
		if err != nil {
			// 다른 프로토콜로 말을 건 뒤 기다리는 서버(HTTP, SMTP 등)는 시간 초과가 아니라
			// "SSH가 아님"이다. 아무것도 받지 못하고 기한이 지났을 때만 시간 초과로 본다.
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() && !gotOther {
				return "", errBannerTimeout
			}
			return "", errNotSSH
		}
	}
	return "", errNotSSH
}

// truncate는 문자열을 최대 n글자로 자른다. 바이트가 아니라 rune 단위라 글자가 깨지지 않는다.
func truncate(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}

// isWeb은 HTTP 요청으로 점검하는 대상인지 알려 준다.
func (e Endpoint) isWeb() bool { return e.Kind == kindHTTPS || e.Kind == kindHTTP }
