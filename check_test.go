package main

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// roundTripFunc는 함수를 http.RoundTripper로 쓰게 해 주는 어댑터다.
// (http.HandlerFunc와 같은 패턴)
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// trackingBody는 Close가 호출됐는지 기록하는 응답 본문이다.
type trackingBody struct {
	io.Reader
	closed bool
}

func (b *trackingBody) Close() error {
	b.closed = true
	return nil
}

func hosts(plan []Observation) []string {
	var hs []string
	for _, o := range plan {
		hs = append(hs, o.Host)
	}
	return hs
}

func TestBuildPlan(t *testing.T) {
	if got := buildPlan(""); len(got) != 4 {
		t.Errorf("no target: %d hosts, want 4", len(got))
	}

	plan := buildPlan("github.com")
	if len(plan) != 5 || plan[4].Host != "github.com" || !plan[4].Target || plan[4].IsBaseline() {
		t.Errorf("separate target: got %+v", plan)
	}

	plan = buildPlan("www.naver.com")
	if len(plan) != 4 || !plan[0].Target {
		t.Errorf("baseline target: got %+v", plan)
	}
	if baseline[0].Target {
		t.Error("buildPlan modified the global baseline slice")
	}
}

func TestCheckAllRunsConcurrently(t *testing.T) {
	plan := buildPlan("github.com")
	started := make(chan string, len(plan))
	release := make(chan struct{})

	probe := func(ctx context.Context, host string) Observation {
		started <- host
		<-release // 모든 검사가 시작할 때까지 아무도 끝나지 않는다
		return Observation{Status: 200}
	}

	done := make(chan []Observation)
	go func() { done <- checkAll(context.Background(), plan, probe, time.Minute) }()

	// 순차 실행이었다면 첫 검사가 release를 기다리느라 두 번째가 시작하지 못한다.
	for range plan {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("not all probes started concurrently")
		}
	}
	close(release)

	if got := <-done; len(got) != len(plan) {
		t.Fatalf("got %d results, want %d", len(got), len(plan))
	}
}

func TestCheckAllKeepsPlanOrder(t *testing.T) {
	plan := buildPlan("github.com")
	order := hosts(plan)

	// 각 검사는 다음 호스트의 검사가 끝난 뒤에야 끝난다.
	// 따라서 완료 순서는 plan의 정반대가 된다.
	finished := make(map[string]chan struct{})
	for _, h := range order {
		finished[h] = make(chan struct{})
	}
	probe := func(ctx context.Context, host string) Observation {
		defer close(finished[host])
		for i, h := range order {
			if h == host && i+1 < len(order) {
				<-finished[order[i+1]]
			}
		}
		return Observation{Status: 200}
	}

	got := checkAll(context.Background(), plan, probe, time.Minute)
	if strings.Join(hosts(got), ",") != strings.Join(order, ",") {
		t.Errorf("order = %v, want %v", hosts(got), order)
	}
	if !got[4].Target {
		t.Error("target flag lost")
	}
}

// waitForCancel은 ctx가 끝날 때까지 기다리는 가짜 Probe다. 응답하지 않는 서버를 흉내 낸다.
func waitForCancel(ctx context.Context, host string) Observation {
	<-ctx.Done()
	return Observation{Failure: failTimeout}
}

func TestCheckAllPerRequestTimeout(t *testing.T) {
	got := checkAll(context.Background(), buildPlan(""), waitForCancel, 10*time.Millisecond)
	for _, o := range got {
		if o.Failure != failTimeout {
			t.Errorf("%s: failure = %q, want TIMEOUT", o.Host, o.Failure)
		}
	}
}

func TestCheckAllTotalTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	got := checkAll(ctx, buildPlan(""), waitForCancel, time.Hour)
	for _, o := range got {
		if o.Failure != failTimeout {
			t.Errorf("%s: failure = %q, want TIMEOUT", o.Host, o.Failure)
		}
	}
}

func TestHTTPSProbeDoesNotFollowRedirectAndClosesBody(t *testing.T) {
	var mu sync.Mutex
	var requests []*http.Request
	var bodies []*trackingBody

	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		requests = append(requests, r)
		body := &trackingBody{Reader: strings.NewReader("moved")}
		bodies = append(bodies, body)
		return &http.Response{
			StatusCode: http.StatusFound,
			Header:     http.Header{"Location": {"https://elsewhere.example/"}},
			Body:       body,
			Request:    r,
		}, nil
	})

	got := httpsProbe(newClient(rt))(context.Background(), "example.com")

	if got.Status != http.StatusFound || got.Failure != "" {
		t.Errorf("got status=%d failure=%q, want 302", got.Status, got.Failure)
	}
	if len(requests) != 1 {
		t.Fatalf("sent %d requests, want 1 (redirect must not be followed)", len(requests))
	}
	r := requests[0]
	if r.Method != http.MethodGet || r.URL.String() != "https://example.com/" {
		t.Errorf("request = %s %s", r.Method, r.URL)
	}
	if ua := r.Header.Get("User-Agent"); ua != userAgent {
		t.Errorf("User-Agent = %q, want %q", ua, userAgent)
	}
	for i, b := range bodies {
		if !b.closed {
			t.Errorf("body %d was not closed", i)
		}
	}
}

func TestHTTPSProbeHonorsCancel(t *testing.T) {
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	got := httpsProbe(newClient(rt))(ctx, "example.com")
	if got.Failure != failTimeout {
		t.Errorf("failure = %q, want TIMEOUT", got.Failure)
	}
}

func TestHTTPSProbeTLSError(t *testing.T) {
	// 로컬 TLS 서버의 자체 서명 인증서는 신뢰되지 않으므로 TLS 오류가 나야 한다.
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0) // 예상된 핸드셰이크 실패 로그를 숨긴다
	srv.StartTLS()
	defer srv.Close()

	client := newClient(&http.Transport{}) // 환경 프록시를 쓰지 않는 빈 Transport
	host := strings.TrimPrefix(srv.URL, "https://")

	got := httpsProbe(client)(context.Background(), host)
	if got.Failure != failTLS {
		t.Errorf("failure = %q, want TLS", got.Failure)
	}
}

func TestHTTPSProbeConnectError(t *testing.T) {
	// 포트를 잠깐 열었다 닫아, 아무도 듣지 않는 로컬 주소를 만든다.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	got := httpsProbe(newClient(&http.Transport{}))(context.Background(), addr)
	if got.Failure != failConnect {
		t.Errorf("failure = %q, want CONNECT", got.Failure)
	}
}

func TestClassifyError(t *testing.T) {
	wrap := func(err error) error {
		return &url.Error{Op: "Get", URL: "https://example.com/", Err: err}
	}
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"deadline", wrap(context.DeadlineExceeded), failTimeout},
		{"canceled", wrap(context.Canceled), failTimeout},
		{"dns timeout", wrap(&net.DNSError{Err: "timeout", IsTimeout: true}), failTimeout},
		{"dns", wrap(&net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", IsNotFound: true}}), failDNS},
		{"unknown authority", wrap(x509.UnknownAuthorityError{}), failTLS},
		{"hostname", wrap(x509.HostnameError{Host: "example.com"}), failTLS},
		{"refused", wrap(&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}), failConnect},
		{"reset", wrap(&net.OpError{Op: "read", Err: syscall.ECONNRESET}), failConnect},
		{"proxy", wrap(&net.OpError{Op: "proxyconnect", Err: errors.New("refused")}), failConnect},
		{"unknown", wrap(errors.New("something odd")), failOther},
		{"wrapped twice", fmt.Errorf("outer: %w", wrap(context.DeadlineExceeded)), failTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyError(tt.err); got != tt.want {
				t.Errorf("classifyError = %q, want %q", got, tt.want)
			}
		})
	}
}
