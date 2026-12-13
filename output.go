package main

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

const groupTarget = "대상" // 상세 표에서 대상 전용 행의 그룹 이름

// render는 판정 결과를 w에 한 번에 출력한다.
// 기본 화면은 결론·근거·다음 행동 세 줄이고, verbose면 호스트별 표를 덧붙인다.
func render(w io.Writer, d Diagnosis, verbose bool) error {
	var b strings.Builder

	headline, evidence, action := summarize(d)
	b.WriteString(headline + "\n")
	b.WriteString(evidence + "\n")
	b.WriteString(action + "\n")

	if verbose {
		b.WriteString("\n")
		writeTable(&b, d.All)
	}

	_, err := io.WriteString(w, b.String())
	return err
}

// summarize는 판정별 세 줄 문구를 만든다.
func summarize(d Diagnosis) (headline, evidence, action string) {
	t := d.Target
	groups := groupSummary(d.Baseline)

	switch d.Verdict {
	case ProxyAuth:
		return t.Host + "에서 프록시 인증을 요구하는 응답을 받았어요.",
			statusLabel(*t) + " · " + compareEvidence(d.Others),
			"회사 프록시를 쓴다면 프록시 인증 상태를 사내 IT 담당자에게 확인하세요."

	case ProxyDenied:
		return t.Host + "에서 중간 프록시가 정책 또는 설정에 따른 거부를 보고했어요.",
			statusLabel(*t) + " · Proxy-Status " + proxyErrorDenied + " · " + compareEvidence(d.Others),
			"보고한 프록시가 회사 것이라는 보장은 없어요. 조직의 접근 정책을 확인하고, 발생 시각과 응답 코드를 사내 IT에 전달하세요."

	case AccessDenied:
		return t.Host + "에서 접근 거부 응답을 받았어요.",
			statusLabel(*t) + " · " + compareEvidence(d.Others) + " · 거부 주체 확인 불가",
			"계정 권한을 확인하고, 회사망이라면 발생 시각과 응답 코드를 사내 IT에 전달하세요."

	case ServiceError:
		return t.Host + "에서 서버 오류 응답을 받았어요.",
			statusLabel(*t) + " · " + compareEvidence(d.Others),
			"대상 서비스나 중간 서버의 오류일 수 있어요. 서비스 공지를 확인하세요."

	case HTTPOther:
		action = "브라우저에서 보이는 응답과 상태 코드를 비교해 보세요."
		if t.Status == 429 {
			action = "요청이 많다는 응답이에요. 잠시 후 다시 시도하세요."
		}
		return t.Host + "에서 정상이 아닌 응답을 받았어요.",
			statusLabel(*t) + " · " + compareEvidence(d.Others),
			action

	case DNSFailure:
		return fmt.Sprintf("%s 모두 이름을 확인하지 못했어요.", scopeLabel(d)),
			groups + targetSuffix(t) + " · 통신사 장애 여부 확인 불가",
			"기기 연결 상태와 같은 네트워크의 다른 기기에서도 문제가 생기는지 확인하세요."

	case NoResponse:
		return fmt.Sprintf("%s 모두 응답을 받지 못했어요.", scopeLabel(d)),
			groups + targetSuffix(t) + " · 원인 구간 확인 불가",
			"다른 앱과 기기에서도 안 되는지 확인하고, 계속되면 인터넷 회선 고객센터에 문의하세요."

	case TargetFailure:
		g, ok := targetFailureGuides[t.Failure]
		if !ok {
			g = targetFailureGuides[failOther]
		}
		return fmt.Sprintf(g.headline, t.Host),
			compareEvidence(d.Others) + " · " + g.evidence,
			g.action

	case TargetReachablePartial:
		return t.Host + "에서 응답을 받았지만, 다른 기준 사이트 일부에 문제가 있어요.",
			statusLabel(*t) + " · " + compareEvidence(d.Others),
			"대상 사이트는 응답해요. 다른 사이트의 오류는 wae --verbose로 확인하세요."

	case Partial:
		return partialSummary(d.Baseline)

	default: // Reachable
		if t == nil {
			return "기준 사이트 4곳에 모두 연결됐어요.",
				groups,
				"특정 사이트가 안 열리면 wae github.com처럼 도메인을 넣어 보세요."
		}
		return t.Host + "에 연결됐어요.",
			statusLabel(*t) + " · " + compareEvidence(d.Others),
			"첫 HTTP 응답까지만 확인했어요. 브라우저에서만 안 되면 로그인이나 프록시 설정 차이를 확인하세요."
	}
}

// partialSummary는 대상 없이 기준 사이트 일부가 실패했을 때의 문구다.
func partialSummary(b []Observation) (headline, evidence, action string) {
	responded := count(b, Observation.Responded)
	succeeded := count(b, Observation.Succeeded)

	evidence = fmt.Sprintf("%s · 성공 %d/%d · 대표 오류 %s",
		groupSummary(b), succeeded, len(b), statusLabel(firstUnsuccessful(b)))

	is403 := func(o Observation) bool { return o.Status == 403 }
	switch {
	case allMatch(b, is403):
		return fmt.Sprintf("기준 사이트 %d곳이 응답했지만 모두 접근을 거부했어요.", len(b)),
			evidence + " · 공통 원인 확인 불가",
			"회사망이라면 발생 시각과 응답 코드를 사내 IT에 전달하세요."
	case responded == len(b):
		headline = "기준 사이트가 모두 응답했지만 일부는 오류 응답이었어요."
	default:
		headline = "기준 사이트 일부에 연결하지 못했어요."
	}
	return headline, evidence, "실패한 사이트와 오류 종류는 wae --verbose로 확인하세요."
}

// targetFailureGuide는 대상만 전송 오류일 때의 오류별 안내다.
type targetFailureGuide struct {
	headline string // %s 자리에 대상 호스트가 들어간다
	evidence string
	action   string
}

var targetFailureGuides = map[string]targetFailureGuide{
	failDNS: {
		"%s의 이름을 확인하지 못했어요.",
		"대상 이름 확인 실패",
		"주소 철자를 확인하세요. 프록시 환경에서는 도메인이 없다는 뜻이 아닐 수도 있어요.",
	},
	failTLS: {
		"%s에서 보안 연결을 확인하지 못했어요.",
		"대상 TLS·인증서 오류",
		"기기의 날짜와 시각이 맞는지, 브라우저에 인증서 경고가 뜨는지 확인하세요.",
	},
	failTimeout: {
		"%s에서 제한 시간 안에 응답을 받지 못했어요.",
		"대상 연결 시간 초과",
		"서비스 공지와 다른 앱에서도 같은 증상이 있는지 확인하세요.",
	},
	failConnect: {
		"%s에 연결하지 못했어요.",
		"대상 연결 수립 실패",
		"서비스 상태와 네트워크 연결을 확인하세요.",
	},
	failOther: {
		"%s에 접속하다가 분류할 수 없는 오류가 났어요.",
		"대상 오류 원인 분류 불가",
		"발생 시각과 브라우저의 오류 메시지를 함께 기록해 두세요.",
	},
}

// scopeLabel은 "기준 사이트 4곳" 또는 "검사한 5곳"을 돌려준다.
func scopeLabel(d Diagnosis) string {
	if d.Target == nil || d.Target.IsBaseline() {
		return fmt.Sprintf("기준 사이트 %d곳", len(d.All))
	}
	return fmt.Sprintf("검사한 %d곳", len(d.All))
}

// targetSuffix는 대상 전용 호스트의 결과를 근거 줄에 덧붙인다.
func targetSuffix(t *Observation) string {
	if t == nil || t.IsBaseline() {
		return ""
	}
	return " · 대상 " + statusLabel(*t)
}

// groupSummary는 "국내 2/2 · 글로벌 1/2"처럼 그룹별 HTTP 응답 수를 만든다.
func groupSummary(b []Observation) string {
	parts := make([]string, 0, 2)
	for _, g := range []string{groupDomestic, groupGlobal} {
		inGroup := func(o Observation) bool { return o.Group == g }
		answered := func(o Observation) bool { return o.Group == g && o.Responded() }
		parts = append(parts, fmt.Sprintf("%s %d/%d", g, count(b, answered), count(b, inGroup)))
	}
	return strings.Join(parts, " · ")
}

// compareEvidence는 비교군 C의 응답 수와, 성공하지 못한 곳이 있으면 그 개수를 만든다.
func compareEvidence(c []Observation) string {
	s := fmt.Sprintf("기준 사이트 %d/%d 응답", count(c, Observation.Responded), len(c))
	if bad := len(c) - count(c, Observation.Succeeded); bad > 0 {
		s += fmt.Sprintf(" · 기준 사이트 이상 %d곳", bad)
	}
	return s
}

// statusLabel은 "HTTP 200" 또는 "TIMEOUT" 같은 짧은 결과 표기다.
func statusLabel(o Observation) string {
	if o.Responded() {
		return fmt.Sprintf("HTTP %d", o.Status)
	}
	return o.Failure
}

// firstUnsuccessful은 표시 순서상 처음으로 성공하지 못한 관측값을 돌려준다.
func firstUnsuccessful(obs []Observation) Observation {
	for _, o := range obs {
		if !o.Succeeded() {
			return o
		}
	}
	return Observation{}
}

// writeTable은 상세 모드의 호스트별 표를 쓴다. 원시 오류 문자열은 쓰지 않는다.
func writeTable(b *strings.Builder, all []Observation) {
	hostWidth := 0
	for _, o := range all {
		hostWidth = max(hostWidth, len(o.Host))
	}

	for _, o := range all {
		group := o.Group
		if !o.IsBaseline() {
			group = groupTarget
		}
		line := fmt.Sprintf("%s %-*s %-8s %6d ms",
			padRight(group, 8), hostWidth, o.Host, statusLabel(o), o.Elapsed.Milliseconds())
		if o.Target && o.IsBaseline() {
			line += "  ← 대상"
		}
		if o.ProxyDenied {
			line += "  (프록시 거부 보고)"
		}
		b.WriteString(line + "\n")
	}
}

// padRight는 화면 폭 기준으로 오른쪽을 공백으로 채운다.
// 한글은 터미널에서 두 칸을 차지하므로 fmt의 %-8s로는 열이 맞지 않는다.
func padRight(s string, width int) string {
	w := 0
	for _, r := range s {
		if utf8.RuneLen(r) > 1 { // 이 프로그램의 비ASCII 문자는 한글뿐이다
			w += 2
		} else {
			w++
		}
	}
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}
