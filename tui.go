package main

// wae tui — Bubble Tea로 만든 실시간 연결 점검 화면.
//
// Bubble Tea는 Elm 아키텍처를 따른다.
//   - Model: 화면에 필요한 모든 상태 (여기서는 model 구조체)
//   - Update: 메시지(키 입력, 점검 결과, 타이머)를 받아 새 상태와 다음 명령(Cmd)을 돌려준다
//   - View: 상태를 문자열로 그린다. 상태를 바꾸지 않는다
//
// 네트워크 점검처럼 오래 걸리는 일은 tea.Cmd(메시지를 돌려주는 함수)로 감싼다.
// Bubble Tea가 Cmd를 별도 goroutine에서 실행하고, 결과 메시지를 Update로 다시 넣어 준다.

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	autoInterval = 30 * time.Second // 자동 새로고침 간격
	historySize  = 10               // 표의 "최근" 열에 보여 줄 결과 수
)

// row는 표의 한 줄 상태다.
type row struct {
	ep       Endpoint
	result   CheckResult
	done     bool       // 이번 회차 결과를 받았는지
	hasValue bool       // 한 번이라도 결과를 받았는지 (새로고침 중에도 이전 값을 보여 준다)
	history  []rowState // 오래된 것부터
}

// model은 TUI 전체 상태다.
type model struct {
	rows     []row
	cursor   int
	round    int // 점검 회차. 늦게 도착한 이전 회차 결과를 버릴 때 쓴다
	lastRun  time.Time
	auto     bool
	info     netInfo
	hasInfo  bool
	showHelp bool
	width    int
	height   int
	filter   string // 보고 있는 그룹. 빈 문자열이면 전체

	checker  checker
	loadInfo func(context.Context) netInfo
}

// 메시지 타입. Update가 switch로 구분한다.
type (
	checkDoneMsg struct {
		round, index int
		result       CheckResult
	}
	infoMsg netInfo
	tickMsg time.Time
)

func newModel(eps []Endpoint, c checker, loadInfo func(context.Context) netInfo) model {
	// 첫 회차(1)는 Init이 시작하므로 여기서 회차와 시각을 미리 정해 둔다.
	m := model{checker: c, loadInfo: loadInfo, auto: true, round: 1, lastRun: time.Now()}
	for _, e := range eps {
		m.rows = append(m.rows, row{ep: e})
	}
	return m
}

// Init은 프로그램 시작 시 한 번 호출된다. 첫 점검과 자동 새로고침 타이머를 시작한다.
func (m model) Init() tea.Cmd {
	return tea.Batch(m.startRoundCmds(m.round), tick())
}

// startRound는 새 회차를 시작한다. 상태를 바꾸므로 Update 안에서만 부른다.
func (m model) startRound() (model, tea.Cmd) {
	m.round++
	m.lastRun = time.Now()
	for i := range m.rows {
		m.rows[i].done = false
	}
	return m, m.startRoundCmds(m.round)
}

// startRoundCmds는 대상마다 점검 Cmd 하나와 로컬 정보 Cmd 하나를 묶는다.
// tea.Batch에 넣은 Cmd들은 동시에 실행된다. v0.1의 checkAll이 goroutine으로 하던 일을
// 여기서는 Bubble Tea가 대신 해 준다.
func (m model) startRoundCmds(round int) tea.Cmd {
	cmds := make([]tea.Cmd, 0, len(m.rows)+1)
	for i, r := range m.rows {
		cmds = append(cmds, checkCmd(m.checker, round, i, r.ep))
	}
	loadInfo := m.loadInfo
	cmds = append(cmds, func() tea.Msg { return infoMsg(loadInfo(context.Background())) })
	return tea.Batch(cmds...)
}

// checkCmd는 대상 하나를 점검하는 Cmd를 만든다. 필요한 값은 모두 인자로 받아
// 클로저 안에서 model을 참조하지 않는다 (Cmd는 다른 goroutine에서 실행된다).
func checkCmd(c checker, round, index int, ep Endpoint) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		return checkDoneMsg{round: round, index: index, result: c.check(ctx, ep)}
	}
}

func tick() tea.Cmd {
	return tea.Tick(autoInterval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// Update는 메시지를 받아 새 model과 다음 Cmd를 돌려준다.
// model은 값으로 전달되므로, 여기서 바꾼 값은 반환해야 반영된다.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		return m.handleKey(msg)

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height

	case checkDoneMsg:
		if msg.round != m.round || msg.index >= len(m.rows) {
			return m, nil // 이전 회차의 늦은 결과는 버린다
		}
		r := &m.rows[msg.index]
		r.result, r.done, r.hasValue = msg.result, true, true
		r.history = append(r.history, msg.result.State())
		if len(r.history) > historySize {
			r.history = r.history[len(r.history)-historySize:]
		}

	case infoMsg:
		m.info, m.hasInfo = netInfo(msg), true

	case tickMsg:
		// 다음 타이머를 항상 다시 건다. 자동 새로고침이 켜져 있을 때만 점검한다.
		if m.auto {
			var cmd tea.Cmd
			m, cmd = m.startRound()
			return m, tea.Batch(cmd, tick())
		}
		return m, tick()
	}
	return m, nil
}

func (m model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "esc":
		m.showHelp = false
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.visible())-1 {
			m.cursor++
		}
	case "g", "home":
		m.cursor = 0
	case "G", "end":
		m.cursor = max(len(m.visible())-1, 0)
	case "tab":
		m.filter, m.cursor = m.nextGroup(+1), 0
	case "shift+tab":
		m.filter, m.cursor = m.nextGroup(-1), 0
	case "r":
		return m.startRound()
	case "a":
		m.auto = !m.auto
	case "?":
		m.showHelp = !m.showHelp
	}
	return m, nil
}

// groups는 표에 나오는 그룹을 처음 나온 순서대로 돌려준다.
func (m model) groups() []string {
	var gs []string
	seen := make(map[string]bool)
	for _, r := range m.rows {
		if !seen[r.ep.Group] {
			seen[r.ep.Group] = true
			gs = append(gs, r.ep.Group)
		}
	}
	return gs
}

// nextGroup은 tab으로 넘길 다음(또는 이전) 필터를 고른다. 순서: 전체 → 그룹1 → … → 전체.
func (m model) nextGroup(step int) string {
	options := append([]string{""}, m.groups()...)
	cur := 0
	for i, g := range options {
		if g == m.filter {
			cur = i
		}
	}
	n := len(options)
	return options[((cur+step)%n+n)%n] // 음수 나머지를 피하는 관용구
}

// visible은 현재 필터에 맞는 줄의 인덱스 목록이다. cursor는 이 목록의 위치를 가리킨다.
func (m model) visible() []int {
	idx := make([]int, 0, len(m.rows))
	for i, r := range m.rows {
		if m.filter == "" || r.ep.Group == m.filter {
			idx = append(idx, i)
		}
	}
	return idx
}

// selected는 커서가 가리키는 줄을 돌려준다. 보이는 줄이 없으면 false.
func (m model) selected() (row, bool) {
	vis := m.visible()
	if len(vis) == 0 || m.cursor >= len(vis) {
		return row{}, false
	}
	return m.rows[vis[m.cursor]], true
}

// ── View ─────────────────────────────────────────────────────────────

var (
	styleTitle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212"))
	styleDim      = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	styleLabel    = lipgloss.NewStyle().Bold(true).Width(12)
	styleHeader   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("252"))
	styleSelected = lipgloss.NewStyle().Background(lipgloss.Color("237"))
	styleHint     = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))

	stateStyles = map[rowState]lipgloss.Style{
		statePending: lipgloss.NewStyle().Foreground(lipgloss.Color("245")),
		stateOK:      lipgloss.NewStyle().Foreground(lipgloss.Color("42")),
		stateWarn:    lipgloss.NewStyle().Foreground(lipgloss.Color("214")),
		stateFail:    lipgloss.NewStyle().Foreground(lipgloss.Color("196")),
	}
)

// View는 상태를 화면 문자열로 그린다. 위에서 아래로 섹션을 이어 붙인다.
func (m model) View() string {
	if m.showHelp {
		return tuiKeyHelp
	}
	top := []string{m.viewHeader(), m.viewNetInfo(), m.viewVerdict()}
	bottom := []string{m.viewDetail(), styleDim.Render("j/k 이동  tab 그룹 전환  r 새로고침  a 자동 새로고침  ? 도움말  q 종료")}

	// 표 위아래 섹션이 쓰는 줄 수를 빼고 남은 높이만큼만 표의 줄을 보여 준다.
	// 창 크기를 아직 모르면(height 0) 모든 줄을 보여 준다.
	maxRows := len(m.rows)
	if m.height > 0 {
		used := lipgloss.Height(strings.Join(top, "\n")) + lipgloss.Height(strings.Join(bottom, "\n")) +
			len(top) + len(bottom) + 3 // 구분선과 표 머리글, 스크롤 안내 줄
		maxRows = max(m.height-used, 3)
	}

	sections := append(top, m.viewTable(maxRows))
	sections = append(sections, bottom...)
	return strings.Join(sections, "\n"+m.rule()+"\n")
}

func (m model) rule() string {
	w := m.width
	if w <= 0 || w > 100 {
		w = 100
	}
	return styleDim.Render(strings.Repeat("─", w))
}

func (m model) viewHeader() string {
	auto := "꺼짐"
	if m.auto {
		auto = fmt.Sprintf("%d초마다", int(autoInterval.Seconds()))
	}
	last := "점검 중"
	if !m.lastRun.IsZero() {
		last = m.lastRun.Format("15:04:05")
	}
	view := "전체"
	if m.filter != "" {
		view = m.filter
	}
	return styleTitle.Render("wae — 왜 안 되지?") +
		styleDim.Render(fmt.Sprintf("   마지막 점검 %s · 자동 새로고침 %s · %d/%d 완료 · 보기: ", last, auto, m.doneCount(), len(m.rows))) +
		styleHeader.Render(view)
}

func (m model) doneCount() int {
	n := 0
	for _, r := range m.rows {
		if r.done {
			n++
		}
	}
	return n
}

func (m model) viewNetInfo() string {
	if !m.hasInfo {
		return styleLabel.Render("내 네트워크") + styleDim.Render("확인 중…")
	}
	or := func(list []string, empty string) string {
		if len(list) == 0 {
			return styleDim.Render(empty)
		}
		return strings.Join(list, ", ")
	}
	gateway := m.info.Gateway
	if gateway == "" {
		gateway = styleDim.Render("확인 불가")
	}
	vpn := styleDim.Render("보이지 않음")
	if len(m.info.VPN) > 0 {
		vpn = "가능성 있음 (" + strings.Join(m.info.VPN, ", ") + ")"
	}

	lines := []string{
		styleLabel.Render("인터페이스") + or(m.info.Interfaces, "연결된 인터페이스 없음"),
		styleLabel.Render("게이트웨이") + gateway + styleDim.Render("   VPN ") + vpn,
		styleLabel.Render("DNS 서버") + or(m.info.DNSServers, "확인 불가"),
		styleLabel.Render("프록시") + or(m.info.Proxies, "환경 변수 없음 (브라우저·시스템 설정은 읽지 않음)"),
	}
	return strings.Join(lines, "\n")
}

func (m model) viewVerdict() string {
	headline, action, hints := m.verdict()
	lines := []string{styleLabel.Render("판정") + headline, styleLabel.Render("다음 행동") + action}
	for _, h := range hints {
		lines = append(lines, styleHint.Render("! "+h))
	}
	return strings.Join(lines, "\n")
}

// verdict는 기준 사이트 4곳에 기존 판정 규칙을 적용하고, 개발 대상에 대한 단서를 덧붙인다.
func (m model) verdict() (headline, action string, hints []string) {
	var obs []Observation
	for _, r := range m.rows {
		if r.ep.Kind != kindHTTPS || (r.ep.Group != groupDomestic && r.ep.Group != groupGlobal) {
			continue
		}
		if !r.hasValue {
			return styleDim.Render("기준 사이트 점검 중…"), styleDim.Render("잠시만 기다려 주세요."), nil
		}
		obs = append(obs, Observation{
			Host: r.ep.Host, Group: r.ep.Group,
			Status: r.result.Status, Failure: r.result.Failure,
			Elapsed: r.result.Elapsed, ProxyDenied: r.result.ProxyDenied,
		})
	}
	d := diagnose(obs)
	headline, _, action = summarize(d)
	if d.Verdict == Reachable {
		action = "특정 서버는 wae tui host:port 형식으로 추가해 점검하세요. 예: wae tui bastion.corp:22"
	}
	return stateStyles[verdictState(d)].Render(headline), action, m.hints()
}

func verdictState(d Diagnosis) rowState {
	if d.Verdict == Reachable {
		return stateOK
	}
	if count(d.Baseline, Observation.Responded) > 0 {
		return stateWarn
	}
	return stateFail
}

// hints는 여러 줄의 결과를 함께 봐야 알 수 있는 단서를 찾는다.
// 원인을 단정하지 않고 "~일 수 있어요"로 표현한다.
func (m model) hints() []string {
	var hints []string
	var ssh22Fail, ssh443OK, ssmOK, directFail, httpsOK, nameViaProxy, userDNSFail, captive bool
	dns53Total, dns53Fail := 0, 0
	for _, r := range m.rows {
		if !r.hasValue {
			continue
		}
		res, ep := r.result, r.ep
		failed := res.State() == stateFail
		switch {
		case ep.Kind == kindSSH && ep.Port == "22" && failed && res.Stage != stageDNS:
			ssh22Fail = true
		case ep.Kind == kindSSH && ep.Port == "443" && !failed:
			ssh443OK = true
		}
		if !ep.isWeb() && failed {
			directFail = true
		}
		if ep.Kind == kindHTTP && ep.Expect != 0 && res.Status != 0 && res.Status != ep.Expect {
			captive = true
		}
		if ep.Kind == kindTCP && ep.Port == "53" {
			dns53Total++
			if failed {
				dns53Fail++
			}
		}
		if strings.HasPrefix(ep.Host, "ssm.") && strings.HasSuffix(ep.Host, ".amazonaws.com") && !failed {
			ssmOK = true
		}
		if ep.Kind == kindHTTPS && !failed {
			httpsOK = true
			if res.DNSErr != "" {
				nameViaProxy = true
			}
		}
		if ep.Group == groupUser && res.Stage == stageDNS {
			userDNSFail = true
		}
	}

	if captive {
		hints = append(hints, "인터넷 연결 확인 주소의 응답이 바뀌어 있어요. Wi-Fi 로그인 페이지(캡티브 포털)를 먼저 통과해야 다른 결과도 믿을 수 있어요.")
	}
	if ssh22Fail && ssh443OK {
		hints = append(hints, "22번 포트 SSH는 안 되지만 443 포트 우회 경로는 돼요. 네트워크가 22번을 막았을 수 있어요. "+
			"~/.ssh/config에서 Hostname을 ssh.github.com·altssh.gitlab.com·altssh.bitbucket.org로, Port를 443으로 바꾸는 방법이 있어요.")
	}
	if dns53Total > 0 && dns53Fail == dns53Total && httpsOK {
		hints = append(hints, "외부 DNS 서버(53번)로 직접 연결이 안 돼요. 이 네트워크가 지정한 DNS만 허용할 수 있어요. 직접 DNS 서버를 설정했다면 확인하세요.")
	}
	if ssh22Fail && ssmOK {
		hints = append(hints, "AWS EC2라면 SSM Session Manager로 22번 포트 없이 443(HTTPS)으로 접속할 수 있어요 (인스턴스에 SSM 에이전트와 IAM 역할 필요).")
	}
	if len(m.info.Proxies) > 0 && directFail && httpsOK {
		hints = append(hints, "프록시 환경 변수가 있어요. HTTPS 점검은 프록시를 거치지만 TCP·SSH 점검은 직접 연결해서 결과가 다를 수 있어요.")
	}
	if nameViaProxy {
		hints = append(hints, "이 기기에서 이름을 찾지 못한 대상이 HTTPS로는 연결됐어요. 프록시가 대신 이름을 찾고 있을 수 있어요.")
	}
	if userDNSFail && len(m.info.VPN) == 0 && m.hasInfo {
		hints = append(hints, "직접 추가한 대상의 이름을 찾지 못했어요. 사내 주소라면 VPN이 연결되어 있는지 확인하세요.")
	}
	return hints
}

// 표 열 너비. 한글은 두 칸을 차지하므로 lipgloss.Width로 화면 폭을 잰다.
const (
	colGroup  = 9
	colKind   = 6
	colDNS    = 8
	colTime   = 8
	colResult = 16
)

func (m model) viewTable(maxRows int) string {
	labelWidth := 6
	for _, r := range m.rows {
		labelWidth = max(labelWidth, lipgloss.Width(r.ep.Label()))
	}
	labelWidth = min(labelWidth, 32)

	header := "    " + cell("그룹", colGroup) + cell("대상", labelWidth+2) + cell("점검", colKind) +
		cell("DNS", colDNS) + cell("연결", colTime) + cell("결과", colResult) + "최근"
	lines := []string{styleHeader.Render(header)}

	// 커서가 가운데쯤 오도록 보여 줄 구간 [start, end)를 고른다.
	vis := m.visible()
	start, end := 0, len(vis)
	if len(vis) > maxRows {
		start = min(max(m.cursor-maxRows/2, 0), len(vis)-maxRows)
		end = start + maxRows
	}

	for pos := start; pos < end; pos++ {
		i := vis[pos]
		r := m.rows[i]
		state := statePending
		if r.hasValue {
			state = r.result.State()
		}
		mark := "  "
		if pos == m.cursor {
			mark = "› "
		}
		line := mark + stateStyles[state].Render(stateSymbol(state)) + " " +
			cell(r.ep.Group, colGroup) +
			cell(truncate(r.ep.Label(), labelWidth), labelWidth+2) +
			cell(r.ep.Kind.String(), colKind) +
			cell(dnsCell(r), colDNS) +
			cell(timeCell(r), colTime) +
			stateStyles[state].Render(cell(resultCell(r), colResult)) +
			historyCell(r.history)
		if pos == m.cursor {
			line = styleSelected.Render(line)
		}
		lines = append(lines, line)
	}

	more := ""
	if start > 0 || end < len(vis) {
		more = fmt.Sprintf("↑ %d개 · ↓ %d개 더 있어요 (j/k로 이동)", start, len(vis)-end)
	}
	lines = append(lines, styleDim.Render(more))
	return strings.Join(lines, "\n")
}

// cell은 s를 화면 폭 w칸에 맞춰 오른쪽을 공백으로 채운다.
func cell(s string, w int) string {
	if gap := w - lipgloss.Width(s); gap > 0 {
		return s + strings.Repeat(" ", gap)
	}
	return s + " "
}

func stateSymbol(s rowState) string {
	switch s {
	case stateOK:
		return "●"
	case stateWarn:
		return "▲"
	case stateFail:
		return "✕"
	default:
		return "○"
	}
}

func dnsCell(r row) string {
	switch {
	case !r.hasValue:
		return "…"
	case r.result.DNSErr != "":
		return "실패"
	case r.result.DNSTime == 0:
		return "IP"
	default:
		return ms(r.result.DNSTime)
	}
}

func timeCell(r row) string {
	if !r.hasValue || r.result.Stage == stageDNS {
		return "-"
	}
	return ms(r.result.Elapsed)
}

func resultCell(r row) string {
	if !r.hasValue {
		return "점검 중"
	}
	res := r.result
	switch {
	case res.Failure != "":
		return res.Failure
	case res.Status != 0:
		return fmt.Sprintf("HTTP %d", res.Status)
	case r.ep.Kind == kindSSH:
		return "SSH 응답"
	default:
		return "포트 열림"
	}
}

func historyCell(h []rowState) string {
	var b strings.Builder
	for _, s := range h {
		b.WriteString(stateStyles[s].Render("•"))
	}
	return b.String()
}

func ms(d time.Duration) string { return fmt.Sprintf("%d ms", d.Milliseconds()) }

// viewDetail은 선택한 줄의 단계별 결과와 안내를 보여 준다.
func (m model) viewDetail() string {
	r, ok := m.selected()
	if !ok {
		return styleDim.Render("이 그룹에는 대상이 없어요.")
	}
	ep, res := r.ep, r.result
	lines := []string{styleHeader.Render(ep.Label()) + styleDim.Render("  "+ep.Kind.String()+" · "+ep.Note)}
	if !r.hasValue {
		return strings.Join(append(lines, styleDim.Render("점검 중…")), "\n")
	}

	// 1. DNS
	dns := ""
	switch {
	case res.DNSErr != "":
		dns = stateStyles[stateFail].Render("실패 "+res.DNSErr) + styleDim.Render(" · "+ms(res.DNSTime))
	case res.DNSTime == 0:
		dns = "IP 주소 직접 입력 (조회 안 함)"
	default:
		dns = addrSummary(res.Addrs) + styleDim.Render(" · "+ms(res.DNSTime))
	}
	lines = append(lines, styleLabel.Render("DNS")+dns)

	// 2. 연결 또는 HTTPS
	if res.Stage != stageDNS {
		if ep.isWeb() {
			extra := ""
			if ep.Expect != 0 {
				extra = fmt.Sprintf(" · 기대 %d", ep.Expect)
			}
			lines = append(lines, styleLabel.Render(ep.Kind.String())+resultCell(r)+styleDim.Render(extra+" · 첫 응답까지 "+ms(res.Elapsed)+" · 환경 변수 프록시를 따름"))
		} else {
			conn := "TCP 연결 성공"
			if res.Stage == stageConnect {
				conn = stateStyles[stateFail].Render("TCP 연결 실패 " + res.Failure)
			}
			lines = append(lines, styleLabel.Render("연결")+conn+styleDim.Render(" · "+ms(res.Elapsed)+" · 프록시 없이 직접 연결"))
		}
	}

	// 3. SSH 배너
	if ep.Kind == kindSSH && res.Stage != stageDNS && res.Stage != stageConnect {
		banner := res.Banner
		if banner == "" {
			banner = stateStyles[stateFail].Render("받지 못함 " + res.Failure)
		}
		lines = append(lines, styleLabel.Render("SSH 배너")+banner)
	}

	lines = append(lines, styleLabel.Render("안내")+guideFor(ep, res))
	return strings.Join(lines, "\n")
}

func addrSummary(addrs []string) string {
	switch len(addrs) {
	case 0:
		return "주소 없음"
	case 1:
		return addrs[0]
	default:
		return fmt.Sprintf("%s 외 %d개", addrs[0], len(addrs)-1)
	}
}

// guideFor는 결과에 맞는 한 줄 안내를 고른다.
func guideFor(ep Endpoint, r CheckResult) string {
	if ep.Kind == kindHTTP && ep.Expect != 0 && r.Failure == "" {
		if r.Status == ep.Expect {
			return fmt.Sprintf("인터넷 연결 확인 주소가 기대한 응답(%d)을 줬어요. Wi-Fi 로그인 페이지가 가로채지 않아요.", ep.Expect)
		}
		return fmt.Sprintf("기대한 %d 대신 HTTP %d가 왔어요. Wi-Fi 로그인 페이지(캡티브 포털)가 가로채는 중일 수 있어요. 브라우저에서 로그인 페이지를 먼저 통과하세요.", ep.Expect, r.Status)
	}
	if ep.isWeb() {
		if ep.AnyStatus && r.Failure == "" {
			return fmt.Sprintf("API 서버까지 연결돼요 (HTTP %d). 인증 없이 요청하면 4xx가 오는 게 정상이에요.", r.Status)
		}
		return httpsGuide(r)
	}
	if r.Failure == "" {
		if ep.Kind == kindSSH {
			if strings.HasSuffix(ep.Host, "github.com") {
				return "SSH 서버까지 연결돼요. 인증이 안 되면 ssh -T git@github.com으로 키 설정을 확인하세요."
			}
			return "SSH 서버까지 연결돼요. 로그인이 안 되면 키·계정 설정을 확인하세요."
		}
		return "포트까지 연결돼요. 문제가 계속되면 그 포트에서 동작하는 프로그램의 설정을 확인하세요."
	}
	switch {
	case r.Stage == stageDNS:
		return "이름을 찾지 못했어요. 주소 철자와, 사내 주소라면 VPN·사내 DNS 연결을 확인하세요."
	case r.Stage == stageConnect && r.Failure == failTimeout:
		return "응답이 없어요. 방화벽이 연결을 막거나 VPN이 필요한 주소일 수 있어요."
	case r.Stage == stageConnect && r.Failure == failConnect:
		return "연결이 거부됐어요. 서버가 이 포트에서 듣고 있지 않거나 방화벽이 거부했을 수 있어요."
	case r.Failure == failNotSSH:
		return "포트는 열려 있지만 SSH 서버가 아닌 것 같아요. 포트 번호를 확인하세요."
	case r.Stage == stageBanner:
		return "포트는 열렸지만 SSH 배너가 오지 않았어요. 중간 장비가 연결을 붙잡고 있을 수 있어요."
	default:
		return "원인을 분류할 수 없어요. 발생 시각과 함께 기록해 두세요."
	}
}

func httpsGuide(r CheckResult) string {
	switch {
	case r.Failure != "":
		g, ok := targetFailureGuides[r.Failure]
		if !ok {
			g = targetFailureGuides[failOther]
		}
		return g.action
	case r.ProxyDenied:
		return "중간 프록시가 정책 또는 설정에 따른 거부를 보고했어요. 조직의 접근 정책을 확인하세요."
	case r.Status == 407:
		return "프록시 인증이 필요해요. 회사 프록시 인증 상태를 사내 IT에 확인하세요."
	case r.Status == 403:
		return "접근 거부 응답이에요. 거부한 주체는 알 수 없어요."
	case r.Status == 429:
		return "요청이 많다는 응답이에요. 잠시 후 다시 시도하세요."
	case r.Status >= 500:
		return "서버 오류 응답이에요. 서비스 공지를 확인하세요."
	case r.Status >= 400:
		return "정상이 아닌 응답이에요. 브라우저에서 보이는 결과와 비교해 보세요."
	default:
		return "HTTPS 첫 응답까지 확인됐어요. 브라우저에서만 안 되면 로그인이나 프록시 설정 차이를 확인하세요."
	}
}

const tuiKeyHelp = `wae tui 키

  j / ↓      아래로 이동
  k / ↑      위로 이동
  g / G      맨 위·맨 아래
  tab        그룹 전환 (전체 → 기준 → 네트워크 → Git → …), shift+tab은 반대로
  r          지금 다시 점검
  a          자동 새로고침 켜기·끄기 (30초)
  ?          도움말 열기·닫기
  q / Ctrl+C 종료

표 기호: ● 연결됨  ▲ HTTP 오류 응답  ✕ 실패  ○ 점검 중
최근 열: 최근 10회 결과 (왼쪽이 오래된 것)

? 또는 esc를 누르면 돌아가요.
`

const tuiUsage = `wae tui — 연결 상태를 실시간 표로 보여 줘요

사용법:
  wae tui [대상...]

대상 형식:
  example.com          HTTPS 검사 (https://example.com/ 첫 응답)
  example.com:5432     TCP 포트 연결 검사
  bastion.corp:22      SSH 검사 (22번 포트는 SSH 배너까지 확인)
  10.0.0.5:22          IP 주소와 점 없는 사내 호스트 이름도 가능

기본 대상 (tab으로 그룹별 보기):
  국내·글로벌   기준 사이트 4곳
  네트워크      Wi-Fi 로그인 페이지 감지(HTTP 204), 외부 DNS 서버 TCP 53
  Git           GitHub·GitLab·Bitbucket의 HTTPS, SSH 22, SSH 443 우회 경로
  패키지        Go 모듈, npm, PyPI, Maven Central, Docker Hub, GHCR
  클라우드      AWS(sts, 서울 리전 ssm), GCP, Azure, Cloudflare API
  AI            Anthropic, OpenAI API

  클라우드 API(*.amazonaws.com, *.googleapis.com, *.azure.com)는 HTTP 응답만
  오면 연결 성공으로 봐요. 다른 리전은 wae tui ssm.us-east-1.amazonaws.com처럼 추가하세요.

알아 둘 점:
  - HTTPS는 환경 변수 프록시를 따르고, TCP·SSH는 프록시 없이 직접 연결해요.
  - SSH는 서버 배너만 읽고 인증하지 않아요. 키나 계정 정보를 보내지 않아요.
  - 30초마다 다시 점검해요. a 키로 끌 수 있어요.
`

// runTUI는 "wae tui" 하위 명령의 진입점이다.
func runTUI(args []string, stdout, stderr io.Writer) int {
	for _, a := range args {
		if a == "-h" || a == "--help" {
			fmt.Fprint(stdout, tuiUsage)
			return exitOK
		}
		if strings.HasPrefix(a, "-") {
			fmt.Fprintf(stderr, "wae tui: 지원하지 않는 옵션이에요: %s\n자세한 사용법은 wae tui --help로 확인하세요.\n", a)
			return exitUsage
		}
	}
	eps, err := parseEndpoints(args)
	if err != nil {
		fmt.Fprintf(stderr, "wae tui: %v\n", err)
		return exitUsage
	}
	if !isTerminal(os.Stdout) {
		fmt.Fprintln(stderr, "wae tui: 터미널에서 실행하세요. 스크립트에서는 wae --json을 쓰세요.")
		return exitUsage
	}

	p := tea.NewProgram(newModel(eps, newChecker(), collectNetInfo), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(stderr, "wae tui: 화면을 시작하지 못했어요: %v\n", err)
		return exitUsage
	}
	return exitOK
}

// isTerminal은 f가 터미널(문자 장치)인지 확인한다. 파이프나 파일이면 false다.
func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
