package main

import (
	"encoding/json"
	"io"
)

// jsonSchemaVersion은 --json 출력 형식의 버전이다. 필드 의미가 바뀌면 올린다.
const jsonSchemaVersion = 1

// 아래 json* 타입은 외부에 내보내는 형식(wire format)이다.
// 내부 타입(Observation, Diagnosis)과 분리해 두면 내부 구조를 바꿔도
// 출력 형식이 함께 흔들리지 않는다.

type jsonReport struct {
	SchemaVersion int               `json:"schema_version"`
	Tool          string            `json:"tool"`
	Target        *string           `json:"target"` // 대상이 없으면 null
	Observations  []jsonObservation `json:"observations"`
	Diagnosis     jsonDiagnosis     `json:"diagnosis"`
	Evidence      string            `json:"evidence"`
	NextAction    string            `json:"next_action"`
}

type jsonObservation struct {
	Host        string  `json:"host"`
	Group       string  `json:"group"` // domestic, global, target
	Target      bool    `json:"target"`
	Status      *int    `json:"status"`  // HTTP 응답이 없으면 null
	Failure     *string `json:"failure"` // HTTP 응답이 있으면 null
	ElapsedMS   int64   `json:"elapsed_ms"`
	ProxyDenied bool    `json:"proxy_denied"`
}

// jsonDiagnosis는 기계용 식별자(id)와 사람용 한국어 문장(message)을 분리해 담는다.
type jsonDiagnosis struct {
	ID       Verdict `json:"id"`
	ExitCode int     `json:"exit_code"`
	Message  string  `json:"message"`
}

// jsonGroups는 화면용 한국어 그룹 이름을 기계용 식별자로 바꾼다.
var jsonGroups = map[string]string{
	groupDomestic: "domestic",
	groupGlobal:   "global",
	"":            "target",
}

// renderJSON은 진단 결과를 JSON 객체 하나로 w에 쓴다.
func renderJSON(w io.Writer, d Diagnosis) error {
	headline, evidence, action := summarize(d)

	report := jsonReport{
		SchemaVersion: jsonSchemaVersion,
		Tool:          userAgent,
		Observations:  make([]jsonObservation, 0, len(d.All)),
		Diagnosis: jsonDiagnosis{
			ID:       d.Verdict,
			ExitCode: d.ExitCode(),
			Message:  headline,
		},
		Evidence:   evidence,
		NextAction: action,
	}
	if d.Target != nil {
		report.Target = &d.Target.Host
	}

	for _, o := range d.All {
		jo := jsonObservation{
			Host:        o.Host,
			Group:       jsonGroups[o.Group],
			Target:      o.Target,
			ElapsedMS:   o.Elapsed.Milliseconds(),
			ProxyDenied: o.ProxyDenied,
		}
		// 루프 변수 o의 필드 주소를 바로 쓰지 않고 지역 변수로 복사한다.
		if o.Responded() {
			status := o.Status
			jo.Status = &status
		} else {
			failure := o.Failure
			jo.Failure = &failure
		}
		report.Observations = append(report.Observations, jo)
	}

	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false) // "<", ">" 등을 <로 바꾸지 않는다
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}
