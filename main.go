// wae는 "왜 안 되지?"에 답하는 한국어 네트워크 진단 CLI다.
// 기준 사이트 4곳과 선택한 도메인 1곳에 HTTPS 요청을 한 번씩 보내고,
// 어디까지 연결됐는지와 다음에 확인할 일을 알려 준다.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"
)

const (
	// totalTimeout은 검사 전체에 주는 시간 예산이다.
	totalTimeout = 5 * time.Second
	// requestTimeout은 호스트 하나에 주는 시간 예산이다.
	requestTimeout = 4 * time.Second
)

// 종료 코드. 02-cli.md의 표를 따른다.
const (
	exitOK    = 0 // 정상 판정 또는 도움말
	exitIssue = 1 // 실패, 부분 이상, 접근 제한, 불확실한 결과
	exitUsage = 2 // 잘못된 인자 또는 내부 오류
)

func main() {
	// "wae tui"는 별도 하위 명령이다. 나머지 인자는 TUI가 해석한다.
	if len(os.Args) > 1 && os.Args[1] == "tui" {
		os.Exit(runTUI(os.Args[2:], os.Stdout, os.Stderr))
	}
	probe := httpsProbe(newClient(nil))
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, probe))
}

// run은 main의 실제 본문이다. 입출력과 Probe를 인자로 받기 때문에
// 테스트에서 네트워크 없이 그대로 호출할 수 있다.
func run(args []string, stdout, stderr io.Writer, probe Probe) int {
	opts, err := parseArgs(args)
	if err != nil {
		fmt.Fprintf(stderr, "wae: %v\n자세한 사용법은 wae --help로 확인하세요.\n", err)
		return exitUsage
	}
	if opts.help {
		fmt.Fprint(stdout, helpText)
		return exitOK
	}

	ctx, cancel := context.WithTimeout(context.Background(), totalTimeout)
	defer cancel()

	startedAt := time.Now() // 문의용 문구의 발생 시각
	results := checkAll(ctx, buildPlan(opts.target), probe, requestTimeout)
	d := diagnose(results)

	if err := output(stdout, d, opts, startedAt); err != nil {
		fmt.Fprintln(stderr, "wae: 결과를 출력하지 못했어요.")
		return exitUsage
	}
	return d.ExitCode()
}

// output은 옵션에 맞는 형식으로 진단 결과를 출력한다.
func output(w io.Writer, d Diagnosis, opts options, startedAt time.Time) error {
	if opts.json {
		return renderJSON(w, d) // JSON은 한 건만 내보내므로 --verbose, --report는 무시한다
	}
	if err := render(w, d, opts.verbose); err != nil {
		return err
	}
	if !opts.report {
		return nil
	}
	if _, err := io.WriteString(w, "\n"); err != nil {
		return err
	}
	return renderReport(w, d, startedAt)
}

// options는 명령줄에서 읽은 설정이다.
type options struct {
	help    bool
	verbose bool
	json    bool   // 사람용 문장 대신 JSON 한 건을 출력한다
	report  bool   // 결과 아래에 문의용 문구를 덧붙인다
	target  string // 정규화된 대상 도메인. 없으면 빈 문자열
}

// parseArgs는 인자를 읽어 options로 바꾼다.
// 도움말은 다른 어떤 인자보다 우선하므로 먼저 찾는다.
func parseArgs(args []string) (options, error) {
	for _, a := range args {
		if a == "-h" || a == "--help" {
			return options{help: true}, nil
		}
	}

	var opts options
	var targets []string
	for _, a := range args {
		switch {
		case a == "--verbose":
			opts.verbose = true // 반복해도 한 번으로 취급한다
		case a == "--json":
			opts.json = true
		case a == "--report":
			opts.report = true
		case strings.HasPrefix(a, "-"):
			return options{}, fmt.Errorf("지원하지 않는 옵션이에요: %s", a)
		default:
			targets = append(targets, a)
		}
	}

	switch len(targets) {
	case 0:
		return opts, nil
	case 1:
		host, err := normalizeHost(targets[0])
		if err != nil {
			return options{}, err
		}
		opts.target = host
		return opts, nil
	default:
		return options{}, errors.New("도메인은 한 개만 입력할 수 있어요")
	}
}

// normalizeHost는 사용자가 입력한 도메인을 정리하고 검증한다.
// 앞뒤 공백 제거 → 소문자 변환 → 끝의 점 한 개 제거 순서로 정리한다.
func normalizeHost(raw string) (string, error) {
	host := strings.ToLower(strings.TrimSpace(raw))
	host = strings.TrimSuffix(host, ".")

	// 흔한 실수에는 구체적인 안내를 준다.
	switch {
	case host == "":
		return "", errors.New("빈 도메인은 검사할 수 없어요")
	case strings.Contains(host, "://"), strings.ContainsAny(host, "/?#@"):
		return "", errors.New("URL 대신 github.com처럼 도메인만 입력하세요")
	case net.ParseIP(strings.Trim(host, "[]")) != nil:
		return "", errors.New("IP 주소는 지원하지 않아요. 도메인을 입력하세요")
	case strings.Contains(host, ":"):
		return "", errors.New("포트 없이 도메인만 입력하세요")
	}

	if err := validateHost(host); err != nil {
		return "", fmt.Errorf("올바른 도메인이 아니에요: %w", err)
	}
	return host, nil
}

// validateHost는 정규화된 호스트명이 02-cli.md의 입력 규칙을 따르는지 확인한다.
func validateHost(host string) error {
	if len(host) > 253 {
		return errors.New("전체 길이는 253자 이하여야 해요")
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return errors.New("example.com처럼 점으로 구분된 이름이어야 해요")
	}
	for _, label := range labels {
		if err := validateLabel(label); err != nil {
			return err
		}
	}
	if isAllDigits(labels[len(labels)-1]) {
		return errors.New("최상위 라벨이 숫자로만 되어 있어요")
	}
	return nil
}

// validateLabel은 점 사이의 이름 하나를 검사한다.
func validateLabel(label string) error {
	if len(label) < 1 || len(label) > 63 {
		return errors.New("점 사이의 이름은 1~63자여야 해요")
	}
	if label[0] == '-' || label[len(label)-1] == '-' {
		return errors.New("이름의 처음과 끝에는 하이픈을 쓸 수 없어요")
	}
	for _, c := range label {
		isLetter := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if !isLetter && !isDigit && c != '-' {
			return errors.New("영문자, 숫자, 하이픈만 쓸 수 있어요")
		}
	}
	return nil
}

func isAllDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

const helpText = `wae — 왜 안 되지?
인터넷이나 특정 사이트가 열리지 않을 때 어디까지 연결됐는지 확인해요.

사용법:
  wae                  기준 사이트 4곳을 검사해요
  wae github.com       기준 사이트와 대상 도메인을 비교해요
  wae --verbose [도메인] 호스트별 결과와 소요 시간을 함께 보여 줘요
  wae --json [도메인]  결과를 JSON 한 건으로 출력해요 (--verbose, --report는 무시)
  wae --report [도메인] 사내 IT나 고객센터에 붙여 넣을 문의용 문구를 덧붙여요
  wae --help           이 도움말을 보여 줘요 (네트워크 요청 없음)
  wae tui [대상...]    실시간 점검 화면 (SSH·TCP 포트, DNS, 내 네트워크 정보)
                       자세한 내용은 wae tui --help

요청 대상:
  국내    www.naver.com, www.daum.net
  글로벌  www.google.com, www.cloudflare.com
  대상    직접 입력한 도메인 (선택)
  각 호스트의 https://<호스트>/ 에 GET 요청을 한 번씩 보내요. 재시도하지 않아요.
  전체 검사는 최대 5초, 호스트 하나는 최대 4초 기다려요.

개인정보:
  위 사이트들과 시스템 DNS, 환경 변수로 설정된 프록시에 연결 정보가 보일 수 있어요.
  wae는 결과를 따로 수집하거나 저장하지 않아요.
  화면에 대상 도메인이 나오니 공유하기 전에 확인하세요.
  --report 문구에는 발생 시각, 호스트, HTTP 상태, 기준 사이트 결과만 들어가요.

한계:
  - 첫 HTTP 응답까지만 확인해요. 리다이렉트를 따라가지 않고 본문도 읽지 않아요.
  - 403이나 시간 초과만으로 회사 차단이나 통신사 장애를 판단하지 않아요.
  - 응답의 Proxy-Status 헤더가 http_request_denied를 명시할 때만 프록시 거부로
    안내해요. 그 프록시가 회사 것이라는 보장은 없어요.
  - 브라우저 전용 프록시(PAC), 로그인, 확장 프로그램 설정과 결과가 다를 수 있어요.

종료 코드:
  0  모두 연결됨 또는 도움말
  1  실패, 부분 이상, 접근 제한, 불확실한 결과
  2  잘못된 인자 또는 내부 오류
`
