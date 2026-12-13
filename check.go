package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"sync"
	"syscall"
	"time"
)

// version은 User-Agent와 JSON 출력에 쓴다.
const version = "0.3"

const userAgent = "wae/" + version

// 그룹 이름. 화면에도 그대로 쓴다.
const (
	groupDomestic = "국내"
	groupGlobal   = "글로벌"
)

// 전송 오류 종류. HTTP 응답을 받지 못했을 때만 쓴다.
const (
	failTimeout = "TIMEOUT"
	failDNS     = "DNS"
	failTLS     = "TLS"
	failConnect = "CONNECT"
	failOther   = "OTHER"
)

// Observation은 호스트 하나를 검사한 결과다.
// Status와 Failure 중 정확히 하나만 채워진다.
type Observation struct {
	Host    string
	Group   string // 기준 사이트면 groupDomestic 또는 groupGlobal, 대상 전용이면 빈 문자열
	Target  bool   // 사용자가 입력한 대상인지
	Status  int    // HTTP 응답이 없으면 0
	Failure string // HTTP 응답이 있으면 빈 문자열
	Elapsed time.Duration

	// ProxyDenied는 비성공 응답에 형식이 올바른 Proxy-Status가 있고,
	// 중간 프록시가 http_request_denied를 명시했을 때만 true다.
	ProxyDenied bool
}

// Responded는 HTTP 응답(상태 코드와 무관)을 받았는지 알려 준다.
func (o Observation) Responded() bool { return o.Status != 0 }

// Succeeded는 2xx·3xx 응답을 받았는지 알려 준다.
func (o Observation) Succeeded() bool { return o.Status >= 200 && o.Status < 400 }

// IsBaseline은 기준 사이트 4곳 중 하나인지 알려 준다.
func (o Observation) IsBaseline() bool { return o.Group != "" }

// Probe는 호스트 하나를 검사한다. ctx가 취소되면 곧바로 반환해야 한다.
// 실제 구현은 httpsProbe이고, 테스트에서는 가짜 함수를 넣는다.
type Probe func(ctx context.Context, host string) Observation

// baseline은 기준 사이트 목록이다. 순서가 곧 화면 표시 순서다.
var baseline = []Observation{
	{Host: "www.naver.com", Group: groupDomestic},
	{Host: "www.daum.net", Group: groupDomestic},
	{Host: "www.google.com", Group: groupGlobal},
	{Host: "www.cloudflare.com", Group: groupGlobal},
}

// buildPlan은 검사할 호스트 목록을 순서대로 만든다.
// 대상이 기준 사이트와 같으면 새 항목을 추가하지 않고 기존 항목에 표시만 한다.
func buildPlan(target string) []Observation {
	plan := make([]Observation, len(baseline))
	copy(plan, baseline) // 전역 슬라이스를 수정하지 않도록 복사한다

	if target == "" {
		return plan
	}
	for i := range plan {
		if plan[i].Host == target {
			plan[i].Target = true
			return plan
		}
	}
	return append(plan, Observation{Host: target, Target: true})
}

// checkAll은 plan의 호스트를 동시에 검사하고, plan과 같은 순서로 결과를 돌려준다.
// 각 goroutine은 미리 만든 results의 자기 인덱스에만 쓰므로 잠금이 필요 없다.
func checkAll(ctx context.Context, plan []Observation, probe Probe, perRequest time.Duration) []Observation {
	results := make([]Observation, len(plan))

	var wg sync.WaitGroup
	for i, p := range plan {
		wg.Add(1)
		go func(i int, p Observation) {
			defer wg.Done()

			reqCtx, cancel := context.WithTimeout(ctx, perRequest)
			defer cancel()

			obs := probe(reqCtx, p.Host)
			// 역할 정보는 호출 측(plan)이 기준이다.
			obs.Host, obs.Group, obs.Target = p.Host, p.Group, p.Target
			results[i] = obs
		}(i, p)
	}
	wg.Wait()

	return results
}

// newClient는 검사용 HTTP 클라이언트를 만든다. rt가 nil이면
// http.DefaultTransport(환경 변수 프록시, 기본 인증서 검증)를 쓴다.
func newClient(rt http.RoundTripper) *http.Client {
	return &http.Client{
		Transport: rt,
		// 리다이렉트를 따라가지 않고 첫 응답을 그대로 돌려받는다.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// httpsProbe는 https://<host>/ 에 GET을 한 번 보내는 Probe를 만든다.
func httpsProbe(client *http.Client) Probe {
	get := urlProbe(client)
	return func(ctx context.Context, host string) Observation {
		obs := get(ctx, "https://"+host+"/")
		obs.Host = host
		return obs
	}
}

// urlProbe는 주어진 URL에 GET을 한 번 보내는 함수를 만든다.
// httpsProbe와 TUI의 HTTP 점검(예: http://…/generate_204)이 함께 쓴다.
func urlProbe(client *http.Client) func(ctx context.Context, rawURL string) Observation {
	return func(ctx context.Context, rawURL string) Observation {
		start := time.Now()

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return Observation{Failure: failOther, Elapsed: time.Since(start)}
		}
		req.Header.Set("User-Agent", userAgent)

		resp, err := client.Do(req)
		elapsed := time.Since(start) // 응답 헤더를 받은 시점(또는 실패 시점)까지
		if err != nil {
			return Observation{Failure: classifyError(err), Elapsed: elapsed}
		}
		// 본문은 읽지 않고 닫기만 한다.
		resp.Body.Close()

		obs := Observation{Status: resp.StatusCode, Elapsed: elapsed}
		// 성공 응답과 함께 온 거부 보고는 서로 충돌하므로 믿지 않는다.
		obs.ProxyDenied = !obs.Succeeded() && proxyDenied(resp.Header)
		return obs
	}
}

// classifyError는 전송 오류를 종류별로 나눈다.
// 문자열 비교 대신 errors.Is / errors.As로 오류 체인을 풀어서 확인한다.
// 순서가 중요하다: 시간 초과 → DNS → TLS → 연결 오류.
func classifyError(err error) string {
	if isTimeout(err) {
		return failTimeout
	}

	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return failDNS
	}

	if isTLSError(err) {
		return failTLS
	}

	var opErr *net.OpError
	if errors.As(err, &opErr) && (opErr.Op == "dial" || opErr.Op == "proxyconnect") {
		return failConnect
	}
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) {
		return failConnect
	}

	return failOther
}

// isTimeout은 기한 초과나 취소로 끝난 요청인지 확인한다.
// 전체 검사가 취소되어 끝나지 못한 요청도 TIMEOUT으로 본다.
func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// isTLSError는 인증서 검증이나 TLS 핸드셰이크 실패인지 확인한다.
func isTLSError(err error) bool {
	var (
		verifyErr   *tls.CertificateVerificationError
		unknownAuth x509.UnknownAuthorityError
		hostnameErr x509.HostnameError
		invalidErr  x509.CertificateInvalidError
		recordErr   tls.RecordHeaderError
		alertErr    tls.AlertError
	)
	return errors.As(err, &verifyErr) ||
		errors.As(err, &unknownAuth) ||
		errors.As(err, &hostnameErr) ||
		errors.As(err, &invalidErr) ||
		errors.As(err, &recordErr) ||
		errors.As(err, &alertErr)
}
