package main

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

// startServer는 127.0.0.1의 임의 포트에서 연결마다 handle을 실행하는 로컬 서버를 띄운다.
// 테스트가 끝나면 자동으로 닫힌다. 외부 네트워크는 쓰지 않는다.
func startServer(t *testing.T, handle func(net.Conn)) Endpoint {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return // 리스너가 닫히면 끝
			}
			go func() {
				defer conn.Close()
				handle(conn)
			}()
		}
	}()

	host, port, _ := net.SplitHostPort(ln.Addr().String())
	return Endpoint{Host: host, Port: port}
}

func writeAndWait(lines string) func(net.Conn) {
	return func(c net.Conn) {
		io.WriteString(c, lines)
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		io.Copy(io.Discard, c) // 클라이언트가 닫을 때까지 기다린다
	}
}

// testChecker는 실제 다이얼러와, 호출되면 안 되는 가짜 DNS·HTTPS를 가진 checker다.
func testChecker(t *testing.T) checker {
	var d net.Dialer
	return checker{
		lookup: func(context.Context, string) ([]string, error) {
			t.Error("lookup must not be called for IP endpoints")
			return nil, errors.New("unexpected")
		},
		dial: d.DialContext,
		https: func(context.Context, string) Observation {
			t.Error("https must not be called")
			return Observation{}
		},
	}
}

func checkWithTimeout(c checker, ep Endpoint, timeout time.Duration) CheckResult {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return c.check(ctx, ep)
}

func TestCheckSSHBanner(t *testing.T) {
	tests := []struct {
		name       string
		handle     func(net.Conn)
		wantBanner string
		wantFail   string
	}{
		{"openssh", writeAndWait("SSH-2.0-OpenSSH_9.6\r\n"), "SSH-2.0-OpenSSH_9.6", ""},
		{"pre-banner lines", writeAndWait("welcome\r\nSSH-2.0-test\r\n"), "SSH-2.0-test", ""},
		{"http server", writeAndWait("HTTP/1.1 400 Bad Request\r\n\r\n"), "", failNotSSH},
		{"closes immediately", func(net.Conn) {}, "", failNotSSH},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ep := startServer(t, tt.handle)
			ep.Kind = kindSSH

			r := checkWithTimeout(testChecker(t), ep, 500*time.Millisecond)
			if r.Banner != tt.wantBanner || r.Failure != tt.wantFail {
				t.Errorf("banner=%q failure=%q, want %q %q", r.Banner, r.Failure, tt.wantBanner, tt.wantFail)
			}
			if tt.wantFail != "" && r.Stage != stageBanner {
				t.Errorf("stage = %q, want %q", r.Stage, stageBanner)
			}
			if len(r.Addrs) != 1 || r.DNSTime != 0 {
				t.Errorf("IP endpoint should skip DNS: addrs=%v dns=%v", r.Addrs, r.DNSTime)
			}
		})
	}
}

func TestCheckSSHSilentServerTimesOut(t *testing.T) {
	// 연결은 받지만 아무것도 보내지 않는 서버. 배너를 기다리다 기한이 지나야 한다.
	ep := startServer(t, func(c net.Conn) {
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		io.Copy(io.Discard, c)
	})
	ep.Kind = kindSSH

	r := checkWithTimeout(testChecker(t), ep, 100*time.Millisecond)
	if r.Failure != failTimeout || r.Stage != stageBanner {
		t.Errorf("failure=%q stage=%q, want TIMEOUT at banner", r.Failure, r.Stage)
	}
}

func TestCheckTCP(t *testing.T) {
	ep := startServer(t, writeAndWait(""))
	ep.Kind = kindTCP

	r := checkWithTimeout(testChecker(t), ep, 2*time.Second)
	if r.Failure != "" || r.State() != stateOK || r.Banner != "" {
		t.Errorf("result = %+v, want open port", r)
	}
}

func TestCheckConnectRefused(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	ln.Close() // 아무도 듣지 않는 포트

	r := checkWithTimeout(testChecker(t), Endpoint{Host: host, Port: port, Kind: kindSSH}, 2*time.Second)
	if r.Failure != failConnect || r.Stage != stageConnect || r.State() != stateFail {
		t.Errorf("failure=%q stage=%q, want CONNECT at connect", r.Failure, r.Stage)
	}
}

func TestCheckDNSFailure(t *testing.T) {
	dnsErr := &net.DNSError{Err: "no such host", Name: "db.corp", IsNotFound: true}
	dialed, httpsCalled := false, false
	c := checker{
		lookup: func(context.Context, string) ([]string, error) { return nil, dnsErr },
		dial: func(context.Context, string, string) (net.Conn, error) {
			dialed = true
			return nil, errors.New("unexpected")
		},
		https: func(ctx context.Context, host string) Observation {
			httpsCalled = true
			return Observation{Status: 200}
		},
	}

	// TCP·SSH: 직접 연결하므로 DNS 실패에서 멈춘다.
	r := checkWithTimeout(c, Endpoint{Host: "db.corp", Port: "5432", Kind: kindTCP}, time.Second)
	if r.Failure != failDNS || r.Stage != stageDNS || dialed {
		t.Errorf("TCP: failure=%q stage=%q dialed=%v", r.Failure, r.Stage, dialed)
	}

	// HTTPS: 프록시가 이름을 찾을 수 있으므로 계속 진행한다.
	r = checkWithTimeout(c, Endpoint{Host: "example.com", Port: "443", Kind: kindHTTPS}, time.Second)
	if !httpsCalled || r.DNSErr != failDNS || r.Failure != "" || r.Status != 200 {
		t.Errorf("HTTPS: called=%v result=%+v", httpsCalled, r)
	}
}

func TestCheckHTTPS(t *testing.T) {
	c := checker{
		lookup: func(context.Context, string) ([]string, error) { return []string{"192.0.2.1", "192.0.2.2"}, nil },
		https: func(ctx context.Context, host string) Observation {
			return Observation{Status: 403, ProxyDenied: true, Elapsed: 30 * time.Millisecond}
		},
	}
	r := checkWithTimeout(c, Endpoint{Host: "example.com", Port: "443", Kind: kindHTTPS}, time.Second)
	if r.Status != 403 || !r.ProxyDenied || r.State() != stateWarn || len(r.Addrs) != 2 {
		t.Errorf("result = %+v", r)
	}

	c.https = func(context.Context, string) Observation { return Observation{Failure: failTLS} }
	r = checkWithTimeout(c, Endpoint{Host: "example.com", Port: "443", Kind: kindHTTPS}, time.Second)
	if r.Failure != failTLS || r.Stage != stageHTTPS || r.State() != stateFail {
		t.Errorf("result = %+v", r)
	}
}

func TestTruncateKeepsRunes(t *testing.T) {
	if got := truncate("가나다라", 2); got != "가나…" {
		t.Errorf("truncate = %q", got)
	}
	if got := truncate("abc", 5); got != "abc" {
		t.Errorf("truncate = %q", got)
	}
}
