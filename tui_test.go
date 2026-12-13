package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// key는 글자 키 입력 메시지를 만든다.
func key(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

// update는 Update를 호출하고 결과를 다시 model 타입으로 꺼낸다.
func update(t *testing.T, m model, msg tea.Msg) (model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	return next.(model), cmd
}

func noInfo(context.Context) netInfo { return netInfo{} }

// fakeChecker는 네트워크 없이 HTTPS 200을 돌려주는 checker다.
func fakeChecker() checker {
	return checker{
		lookup: func(context.Context, string) ([]string, error) { return []string{"192.0.2.1"}, nil },
		get:    func(context.Context, string) Observation { return Observation{Status: 200} },
	}
}

// done은 index번째 줄에 현재 회차의 결과를 넣는다.
func done(t *testing.T, m model, index int, r CheckResult) model {
	t.Helper()
	m, _ = update(t, m, checkDoneMsg{round: m.round, index: index, result: r})
	return m
}

func indexOf(t *testing.T, m model, label string, kind checkKind) int {
	t.Helper()
	for i, r := range m.rows {
		if r.ep.Label() == label && r.ep.Kind == kind {
			return i
		}
	}
	t.Fatalf("row %s (%v) not found", label, kind)
	return -1
}

// runCmd는 Cmd를 실행하고, 묶음(BatchMsg)이면 펼쳐서 모든 메시지를 모은다.
// Bubble Tea가 런타임에 하는 일을 테스트에서 동기적으로 흉내 낸다. 타이머 Cmd는 건너뛴다.
func runCmd(cmd tea.Cmd, skip func(tea.Cmd) bool) []tea.Msg {
	if cmd == nil || skip(cmd) {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var msgs []tea.Msg
		for _, c := range batch {
			msgs = append(msgs, runCmd(c, skip)...)
		}
		return msgs
	}
	return []tea.Msg{msg}
}

func TestModelRunsFirstRoundFromInit(t *testing.T) {
	eps := defaultEndpoints()[:4] // 기준 사이트만
	m := newModel(eps, fakeChecker(), noInfo)

	// Init은 [점검 묶음, 타이머]를 돌려준다. 타이머(30초)는 실행하지 않는다.
	batch := m.Init()().(tea.BatchMsg)
	msgs := runCmd(batch[0], func(tea.Cmd) bool { return false })
	if len(msgs) != len(eps)+1 { // 대상별 결과 + 로컬 정보
		t.Fatalf("got %d messages, want %d", len(msgs), len(eps)+1)
	}
	for _, msg := range msgs {
		m, _ = update(t, m, msg)
	}

	if m.doneCount() != len(eps) || !m.hasInfo {
		t.Fatalf("done=%d hasInfo=%v", m.doneCount(), m.hasInfo)
	}
	headline, _, _ := m.verdict()
	if !strings.Contains(headline, "기준 사이트 4곳에 모두 연결됐어요") {
		t.Errorf("headline = %q", headline)
	}
}

func TestModelIgnoresStaleRound(t *testing.T) {
	m := newModel(defaultEndpoints(), fakeChecker(), noInfo)
	m, _ = update(t, m, key("r")) // 회차 2 시작
	if m.round != 2 {
		t.Fatalf("round = %d, want 2", m.round)
	}

	m, _ = update(t, m, checkDoneMsg{round: 1, index: 0, result: CheckResult{Status: 200}})
	if m.rows[0].hasValue {
		t.Error("result from previous round was applied")
	}
	m = done(t, m, 0, CheckResult{Status: 200})
	if !m.rows[0].done {
		t.Error("current round result was not applied")
	}
}

func TestModelKeys(t *testing.T) {
	m := newModel(defaultEndpoints(), fakeChecker(), noInfo)

	m, _ = update(t, m, key("k"))
	if m.cursor != 0 {
		t.Errorf("cursor moved above top: %d", m.cursor)
	}
	for range len(m.rows) + 3 {
		m, _ = update(t, m, key("j"))
	}
	if m.cursor != len(m.rows)-1 {
		t.Errorf("cursor = %d, want last row %d", m.cursor, len(m.rows)-1)
	}
	m, _ = update(t, m, tea.KeyMsg{Type: tea.KeyUp})
	if m.cursor != len(m.rows)-2 {
		t.Errorf("up arrow: cursor = %d", m.cursor)
	}

	m, _ = update(t, m, key("a"))
	if m.auto {
		t.Error("a should turn auto refresh off")
	}
	m, _ = update(t, m, key("?"))
	if !strings.Contains(m.View(), "wae tui 키") {
		t.Error("? should show key help")
	}
	m, _ = update(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.showHelp {
		t.Error("esc should close help")
	}

	_, cmd := update(t, m, key("q"))
	if cmd == nil {
		t.Fatal("q returned no command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Error("q should quit")
	}
}

func TestModelTick(t *testing.T) {
	m := newModel(defaultEndpoints(), fakeChecker(), noInfo)

	m, cmd := update(t, m, tickMsg{})
	if m.round != 2 || cmd == nil {
		t.Errorf("auto on: round=%d cmd=%v, want new round", m.round, cmd != nil)
	}

	m, _ = update(t, m, key("a")) // 끄기
	m, cmd = update(t, m, tickMsg{})
	if m.round != 2 || cmd == nil {
		t.Errorf("auto off: round=%d, want unchanged and next tick scheduled", m.round)
	}
}

func TestModelHistoryIsCapped(t *testing.T) {
	m := newModel(defaultEndpoints(), fakeChecker(), noInfo)
	for i := range historySize + 5 {
		r := CheckResult{Status: 200}
		if i%2 == 0 {
			r = CheckResult{Failure: failTimeout}
		}
		m = done(t, m, 0, r)
		m, _ = update(t, m, key("r"))
	}
	if got := len(m.rows[0].history); got != historySize {
		t.Errorf("history length = %d, want %d", got, historySize)
	}
}

// allOK는 모든 줄에 성공 결과를 넣는다.
func allOK(t *testing.T, m model) model {
	for i, r := range m.rows {
		res := CheckResult{Addrs: []string{"192.0.2.1"}}
		if r.ep.Kind == kindHTTPS {
			res.Status = 200
		} else if r.ep.Kind == kindSSH {
			res.Banner = "SSH-2.0-test"
		}
		m = done(t, m, i, res)
	}
	return m
}

func TestHintSSHPort22Blocked(t *testing.T) {
	m := allOK(t, newModel(defaultEndpoints(), fakeChecker(), noInfo))
	_, _, hints := m.verdict()
	if len(hints) != 0 {
		t.Errorf("all OK: unexpected hints %v", hints)
	}

	for _, label := range []string{"github.com:22", "gitlab.com:22"} {
		m = done(t, m, indexOf(t, m, label, kindSSH), CheckResult{Failure: failTimeout, Stage: stageConnect})
	}
	_, _, hints = m.verdict()
	if len(hints) != 2 || !strings.Contains(hints[0], "443 포트 우회 경로는 돼요") || !strings.Contains(hints[1], "SSM Session Manager") {
		t.Errorf("hints = %v", hints)
	}

	// SSM이 안 되면 Session Manager 안내는 하지 않는다.
	m = done(t, m, indexOf(t, m, "ssm.ap-northeast-2.amazonaws.com", kindHTTPS), CheckResult{Failure: failTimeout, Stage: stageHTTPS})
	_, _, hints = m.verdict()
	if len(hints) != 1 {
		t.Errorf("SSM down: hints = %v", hints)
	}
}

func TestCloudAPIAnyStatusIsOK(t *testing.T) {
	ep, err := parseEndpoint("ssm.us-east-1.amazonaws.com")
	if err != nil || !ep.AnyStatus {
		t.Fatalf("ep=%+v err=%v, want AnyStatus", ep, err)
	}
	if ep, _ := parseEndpoint("example.com"); ep.AnyStatus {
		t.Error("example.com should not be AnyStatus")
	}

	c := checker{
		lookup: func(context.Context, string) ([]string, error) { return []string{"192.0.2.1"}, nil },
		get:    func(context.Context, string) Observation { return Observation{Status: 400} },
	}
	r := c.check(context.Background(), ep)
	if r.State() != stateOK {
		t.Errorf("cloud API 400: state = %v, want OK", r.State())
	}
	if g := guideFor(ep, r); !strings.Contains(g, "API 서버까지 연결돼요 (HTTP 400)") {
		t.Errorf("guide = %q", g)
	}

	r = c.check(context.Background(), Endpoint{Host: "example.com", Port: "443", Kind: kindHTTPS})
	if r.State() != stateWarn {
		t.Errorf("normal site 400: state = %v, want warn", r.State())
	}
}

func TestHintProxyAndVPN(t *testing.T) {
	eps, _ := parseEndpoints([]string{"db.corp:5432"})
	m := allOK(t, newModel(eps, fakeChecker(), noInfo))
	m, _ = update(t, m, infoMsg(netInfo{Proxies: []string{"HTTPS_PROXY=http://proxy.corp:3128"}}))
	m = done(t, m, indexOf(t, m, "db.corp:5432", kindTCP), CheckResult{Failure: failDNS, Stage: stageDNS, DNSErr: failDNS})

	_, _, hints := m.verdict()
	joined := strings.Join(hints, "\n")
	for _, want := range []string{"TCP·SSH 점검은 직접 연결", "VPN이 연결되어 있는지"} {
		if !strings.Contains(joined, want) {
			t.Errorf("hints missing %q:\n%s", want, joined)
		}
	}
}

func TestViewShowsRowsAndDetail(t *testing.T) {
	m := newModel(defaultEndpoints(), fakeChecker(), noInfo)
	if v := m.View(); !strings.Contains(v, "기준 사이트 점검 중") || !strings.Contains(v, "점검 중") {
		t.Errorf("pending view:\n%s", v)
	}

	m = allOK(t, m)
	i := indexOf(t, m, "github.com:22", kindSSH)
	m = done(t, m, i, CheckResult{Addrs: []string{"192.0.2.1"}, Failure: failNotSSH, Stage: stageBanner})
	m.cursor = i

	v := m.View()
	for _, want := range []string{"www.naver.com", "ssh.github.com:443", "NOT_SSH", "SSH 서버가 아닌 것 같아요", "TCP 연결 성공", "HTTP 200"} {
		if !strings.Contains(v, want) {
			t.Errorf("view missing %q", want)
		}
	}
}

func TestGuideFor(t *testing.T) {
	ssh := Endpoint{Host: "bastion", Port: "22", Kind: kindSSH}
	tests := []struct {
		r    CheckResult
		want string
	}{
		{CheckResult{Failure: failDNS, Stage: stageDNS}, "VPN·사내 DNS"},
		{CheckResult{Failure: failTimeout, Stage: stageConnect}, "방화벽이 연결을 막거나"},
		{CheckResult{Failure: failConnect, Stage: stageConnect}, "연결이 거부됐어요"},
		{CheckResult{Failure: failTimeout, Stage: stageBanner}, "SSH 배너가 오지 않았어요"},
		{CheckResult{Banner: "SSH-2.0-x"}, "SSH 서버까지 연결돼요"},
	}
	for _, tt := range tests {
		if got := guideFor(ssh, tt.r); !strings.Contains(got, tt.want) {
			t.Errorf("guideFor(%+v) = %q, want %q", tt.r, got, tt.want)
		}
	}

	https := Endpoint{Host: "example.com", Port: "443", Kind: kindHTTPS}
	if got := guideFor(https, CheckResult{Status: 403, ProxyDenied: true}); !strings.Contains(got, "중간 프록시") {
		t.Errorf("proxy denied guide = %q", got)
	}
	if got := guideFor(https, CheckResult{Failure: failTLS, Stage: stageHTTPS}); !strings.Contains(got, "날짜와 시각") {
		t.Errorf("TLS guide = %q", got)
	}
}

func TestRunTUIArgs(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := runTUI([]string{"--help"}, &out, &errOut); code != exitOK || !strings.Contains(out.String(), "wae tui [대상...]") {
		t.Errorf("--help: code=%d out=%q", code, out.String())
	}

	for _, args := range [][]string{{"--json"}, {"bad:99999"}, {"https://example.com"}} {
		out.Reset()
		errOut.Reset()
		if code := runTUI(args, &out, &errOut); code != exitUsage || errOut.Len() == 0 || out.Len() != 0 {
			t.Errorf("%q: code=%d stdout=%q stderr=%q", args, code, out.String(), errOut.String())
		}
	}
}

func TestIsTerminalFalseForFile(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Error("regular file reported as terminal")
	}
}

func TestHTTPCheckExpectStatus(t *testing.T) {
	var gotURL string
	c := checker{
		lookup: func(context.Context, string) ([]string, error) { return []string{"192.0.2.1"}, nil },
		get: func(ctx context.Context, rawURL string) Observation {
			gotURL = rawURL
			return Observation{Status: 302} // 캡티브 포털이 로그인 페이지로 돌려보낸 상황
		},
	}
	ep := Endpoint{Host: "connectivitycheck.gstatic.com", Port: "80", Kind: kindHTTP, Path: "/generate_204", Expect: 204}

	r := c.check(context.Background(), ep)
	if gotURL != "http://connectivitycheck.gstatic.com/generate_204" {
		t.Errorf("url = %q", gotURL)
	}
	if r.State() != stateWarn {
		t.Errorf("302 instead of 204: state = %v, want warn", r.State())
	}
	if g := guideFor(ep, r); !strings.Contains(g, "캡티브 포털") {
		t.Errorf("guide = %q", g)
	}

	c.get = func(context.Context, string) Observation { return Observation{Status: 204} }
	if r := c.check(context.Background(), ep); r.State() != stateOK {
		t.Errorf("204: state = %v, want OK", r.State())
	}
}

func TestHintCaptivePortalAndDNS53(t *testing.T) {
	m := allOK(t, newModel(defaultEndpoints(), fakeChecker(), noInfo))
	m = done(t, m, indexOf(t, m, "connectivitycheck.gstatic.com/generate_204", kindHTTP), CheckResult{Status: 200, Expect: 204})
	for _, label := range []string{"1.1.1.1:53", "8.8.8.8:53"} {
		m = done(t, m, indexOf(t, m, label, kindTCP), CheckResult{Failure: failTimeout, Stage: stageConnect})
	}

	_, _, hints := m.verdict()
	joined := strings.Join(hints, "\n")
	for _, want := range []string{"캡티브 포털", "외부 DNS 서버(53번)"} {
		if !strings.Contains(joined, want) {
			t.Errorf("hints missing %q:\n%s", want, joined)
		}
	}

	// DNS 서버 하나라도 되면 53번 안내는 하지 않는다.
	m = done(t, m, indexOf(t, m, "8.8.8.8:53", kindTCP), CheckResult{})
	_, _, hints = m.verdict()
	if strings.Contains(strings.Join(hints, "\n"), "53번") {
		t.Errorf("one DNS server OK but hint shown: %v", hints)
	}
}

func TestGroupFilter(t *testing.T) {
	m := newModel(defaultEndpoints(), fakeChecker(), noInfo)
	groups := m.groups()
	if groups[0] != groupDomestic || groups[1] != groupGlobal {
		t.Fatalf("groups = %v", groups)
	}

	m.cursor = 3
	m, _ = update(t, m, tea.KeyMsg{Type: tea.KeyTab})
	if m.filter != groupDomestic || m.cursor != 0 || len(m.visible()) != 2 {
		t.Errorf("tab: filter=%q cursor=%d visible=%d", m.filter, m.cursor, len(m.visible()))
	}

	// 마지막 그룹에서 tab을 누르면 전체로 돌아온다. shift+tab은 반대 방향이다.
	for range groups {
		m, _ = update(t, m, tea.KeyMsg{Type: tea.KeyTab})
	}
	if m.filter != "" {
		t.Errorf("wrap around: filter = %q, want all", m.filter)
	}
	m, _ = update(t, m, tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.filter != groups[len(groups)-1] {
		t.Errorf("shift+tab: filter = %q, want %q", m.filter, groups[len(groups)-1])
	}

	// 필터 안에서 커서는 보이는 줄 끝을 넘지 않고, 상세는 보이는 줄을 따른다.
	m.filter = groupAI
	for range 10 {
		m, _ = update(t, m, key("j"))
	}
	r, _ := m.selected()
	if m.cursor != len(m.visible())-1 || r.ep.Group != groupAI {
		t.Errorf("cursor=%d selected=%+v", m.cursor, r.ep)
	}
}

func TestTableScrollsToFitHeight(t *testing.T) {
	m := newModel(defaultEndpoints(), fakeChecker(), noInfo)
	m, _ = update(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})

	m, _ = update(t, m, key("G")) // 맨 아래로
	v := m.View()
	if lines := strings.Count(v, "\n") + 1; lines > 30 {
		t.Errorf("view has %d lines, want <= 30", lines)
	}
	last := m.rows[len(m.rows)-1].ep.Label()
	if !strings.Contains(v, last) || strings.Contains(v, "www.naver.com ") {
		t.Errorf("bottom of list should be visible and top scrolled away")
	}
	if !strings.Contains(v, "개 더 있어요") {
		t.Error("missing scroll indicator")
	}

	m, _ = update(t, m, key("g"))
	if v := m.View(); !strings.Contains(v, "www.naver.com") {
		t.Error("g should scroll back to top")
	}
}
