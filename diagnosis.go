package main

// Verdict는 판정 ID다. 03-diagnosis.md의 판정 순서 표와 같다.
type Verdict string

const (
	ProxyAuth              Verdict = "PROXY_AUTH"
	ProxyDenied            Verdict = "PROXY_DENIED"
	AccessDenied           Verdict = "ACCESS_DENIED"
	ServiceError           Verdict = "SERVICE_ERROR"
	HTTPOther              Verdict = "HTTP_OTHER"
	DNSFailure             Verdict = "DNS_FAILURE"
	NoResponse             Verdict = "NO_RESPONSE"
	TargetFailure          Verdict = "TARGET_FAILURE"
	TargetReachablePartial Verdict = "TARGET_REACHABLE_PARTIAL"
	Partial                Verdict = "PARTIAL"
	Reachable              Verdict = "REACHABLE"
)

// Diagnosis는 판정 결과와 그 근거가 되는 관측값 묶음이다.
type Diagnosis struct {
	Verdict  Verdict
	All      []Observation // 검사한 고유 호스트 전체 (표시 순서)
	Target   *Observation  // 대상 T. 없으면 nil
	Baseline []Observation // 기준 집합 B (국내·글로벌 요약용)
	Others   []Observation // 비교군 C: B에서 T를 뺀 집합
}

// ExitCode는 판정에 맞는 종료 코드를 돌려준다. REACHABLE만 0이다.
func (d Diagnosis) ExitCode() int {
	if d.Verdict == Reachable {
		return exitOK
	}
	return exitIssue
}

// diagnose는 관측값을 받아 판정을 내리는 순수 함수다.
// 네트워크나 시간에 의존하지 않으므로 표 기반 테스트로 모든 규칙을 확인할 수 있다.
func diagnose(all []Observation) Diagnosis {
	d := Diagnosis{All: all}
	for i := range all {
		o := all[i]
		if o.Target {
			d.Target = &all[i]
		}
		if o.IsBaseline() {
			d.Baseline = append(d.Baseline, o)
			if !o.Target {
				d.Others = append(d.Others, o)
			}
		}
	}
	d.Verdict = decide(d.Target, d.Baseline, d.Others, all)
	return d
}

// decide는 위에서부터 처음 맞는 규칙 하나를 고른다.
func decide(t *Observation, b, c, all []Observation) Verdict {
	// 1~4: 대상이 HTTP 응답을 받았지만 성공이 아닌 경우
	if t != nil && t.Responded() && !t.Succeeded() {
		switch {
		case t.Status == 407:
			return ProxyAuth
		case t.ProxyDenied:
			// 상태 코드보다 명시적인 프록시 거부 보고를 우선한다.
			return ProxyDenied
		case t.Status == 403:
			return AccessDenied
		case t.Status >= 500 && t.Status < 600:
			return ServiceError
		default:
			return HTTPOther
		}
	}

	// 5~6: 검사한 모든 호스트가 함께 실패한 경우
	if allMatch(all, func(o Observation) bool { return o.Failure == failDNS }) {
		return DNSFailure
	}
	if count(all, Observation.Responded) == 0 {
		return NoResponse
	}

	// 7~8: 대상 결과와 비교군 비교
	if t != nil && !t.Responded() && count(c, Observation.Responded) > 0 {
		return TargetFailure
	}
	if t != nil && t.Succeeded() && count(c, Observation.Succeeded) < len(c) {
		return TargetReachablePartial
	}

	// 9: 대상 없이 기준 사이트 일부가 실패한 경우
	if t == nil && count(b, Observation.Succeeded) < len(b) {
		return Partial
	}

	return Reachable
}

// count는 조건을 만족하는 관측값의 개수를 센다.
// Observation.Responded 같은 메서드 값을 그대로 넘길 수 있다.
func count(obs []Observation, ok func(Observation) bool) int {
	n := 0
	for _, o := range obs {
		if ok(o) {
			n++
		}
	}
	return n
}

// allMatch는 비어 있지 않은 obs가 모두 조건을 만족하는지 확인한다.
func allMatch(obs []Observation, ok func(Observation) bool) bool {
	return len(obs) > 0 && count(obs, ok) == len(obs)
}
