package main

import (
	"fmt"
	"io"
	"strings"
	"time"
)

// reportTimeLayout은 문의용 문구의 시각 형식이다. 시간대 이름과 UTC 오프셋을 함께 적어
// 다른 지역의 담당자도 같은 시점을 가리킬 수 있게 한다.
const reportTimeLayout = "2006-01-02 15:04:05 MST (-07:00)"

// renderReport는 사내 IT나 고객센터에 그대로 붙여 넣을 수 있는 문의용 문구를 쓴다.
//
// 담는 것: 로컬 발생 시각, 호스트명, HTTP 상태 또는 오류 종류, 기준 사이트 비교 결과.
// 담지 않는 것: 응답 본문, 프록시 이름·details, 원시 오류, 소요 시간, IP 주소.
//
// at은 검사를 시작한 시각이다. 인자로 받기 때문에 테스트에서 고정할 수 있다.
func renderReport(w io.Writer, d Diagnosis, at time.Time) error {
	headline, _, _ := summarize(d)

	var b strings.Builder
	b.WriteString("[연결 문의용 기록] 아래 내용을 복사해 전달하세요.\n")
	fmt.Fprintf(&b, "발생 시각: %s\n", at.Format(reportTimeLayout))
	fmt.Fprintf(&b, "요약: %s (%s)\n", headline, d.Verdict)

	if t := d.Target; t != nil {
		fmt.Fprintf(&b, "대상: %s — %s\n", t.Host, reportStatus(*t))
	} else {
		b.WriteString("대상: 지정하지 않음\n")
	}

	fmt.Fprintf(&b, "기준 사이트: %d곳 중 %d곳 응답, %d곳 연결 성공\n",
		len(d.Baseline), count(d.Baseline, Observation.Responded), count(d.Baseline, Observation.Succeeded))
	for _, o := range d.Baseline {
		fmt.Fprintf(&b, "  - %s %s: %s\n", o.Group, o.Host, reportStatus(o))
	}

	fmt.Fprintf(&b, "확인 범위: 터미널에서 각 사이트의 첫 HTTP 응답까지만 확인했어요 (wae %s). "+
		"브라우저 결과와 다를 수 있고, 거부 주체나 장애 구간은 확인하지 못했어요.\n", version)

	_, err := io.WriteString(w, b.String())
	return err
}

// reportStatus는 "HTTP 403" 또는 "TIMEOUT"에, 프록시 거부 보고가 있으면 그 사실만 덧붙인다.
func reportStatus(o Observation) string {
	s := statusLabel(o)
	if o.ProxyDenied {
		s += " (중간 프록시가 거부를 보고함)"
	}
	return s
}
