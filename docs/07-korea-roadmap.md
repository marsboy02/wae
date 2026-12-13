# 07 · 한국 특화 확장과 참고 자료

이 문서는 후속 설계안이다. 아직 제공되지 않는 기능을 사용 가능하다고 설명하지 않는다.

## v0.2 · 회사에서 특정 사이트가 열리지 않을 때

> 상태: 구현됨(v0.2). 판정 조건은 [진단 규칙](03-diagnosis.md), 문의용 문구는 `--report`([CLI 계약](02-cli.md)).

기존 HTTPS 응답에 포함된 표준 Proxy-Status 정보를 검토한다. RFC 9209의 구조화 필드를 올바르게 해석하고, 신뢰할 수 있는 응답에서 명시적인 거부 정보가 있을 때만 “중간 프록시가 정책 또는 설정에 따른 거부를 보고했어요”라고 표시한다. 실제 주체가 사용자의 회사라는 보장은 없다.

| 증거 | 표시할 결과 |
|---|---|
| 명시적인 http_request_denied | 중간 프록시가 거부를 보고함. 조직의 접근 정책 확인 권장 |
| 407만 관측 | 프록시 인증 확인 |
| 403만 관측 | 접근 거부, 주체 미상 |
| 헤더 누락·손상·서로 충돌 | 정책 원인 확인 불가. 기존 관측 결과 유지 |

오류 본문이나 사내 차단 페이지를 저장하지 않는다. 문의용 문구에는 로컬 발생 시각, 호스트명, HTTP 상태, 비교군 결과만 넣고 사용자가 직접 공유한다. 대상 도메인이나 사내 정보를 외부 장애 확인 서비스에 전달하지 않는다.

## v0.2 · 접속망 식별

> 상태: 미구현. 조회 제공자의 약관, 호출 제한, 한국 커버리지를 정한 뒤 진행한다.

공인 IP 기반 외부 조회는 사용자에게 제공자와 전송 범위를 안내한 뒤 선택적으로 활성화한다. 조회하지 못해도 기본 진단이 동작해야 한다. 출력 명칭은 “관측된 접속망”으로 한다.

| 국내 유선망 | 대표 ASN 예시 | 자료 |
|---|---|---|
| KT | AS4766 | [Cloudflare Radar](https://radar.cloudflare.com/routing/as4766) |
| SK브로드밴드 | AS9318 | [Cloudflare Radar](https://radar.cloudflare.com/routing/as9318) |
| LG유플러스 | AS3786 | [Cloudflare Radar](https://radar.cloudflare.com/routing/as3786) |

표는 초기 검토용이며 완전한 통신사 목록이 아니다. 한 사업자가 여러 ASN을 사용할 수 있다. 기업망, VPN, 재판매 회선에서는 실제 가입처와 외부에 나타나는 망이 다를 수 있다. 관측되지 않은 사업자를 임의로 채우지 않는다.

## v0.3 · 공개 장애 정보

[Cloudflare Radar 장애 정보](https://developers.cloudflare.com/radar/investigate/outages/)와 [IODA](https://ioda.inetintel.cc.gatech.edu/)를 후보로 검토한다. [RIPE Atlas 공개 측정](https://atlas.ripe.net/measurements/public)은 국내 ASN별 관측 지점이 충분한지 검증하는 보조 자료다. 세 통신사에서 동일한 수준의 실시간 자료를 얻을 수 있다고 가정하지 않는다.

| 상태 | 의미 |
|---|---|
| REPORTED | 해당 망과 시간대에 대응하는 공개 장애 기록이 있음 |
| ANOMALY | 트래픽 변화 등 이상 신호만 존재 |
| NO_SIGNAL | 유효한 관측 범위에 최근 이상 신호가 없음 |
| UNKNOWN | 오프라인, 제공자 오류, 자료 노후, 관측 범위 불명, ASN 미식별 |

- 로컬 결과와 외부 신호를 별도 줄에 표시한다. 출처, 관측 시각과 시간대를 병기한다. 과거 기록은 현재 장애로 해석하지 않는다.
- 전체 연결이 끊겨 조회에 실패하면 UNKNOWN이다. 한 사용자 환경에서 다른 통신사의 실제 회선 품질을 측정했다고 주장하지 않는다.
- 연동 전 제공자별 인증, 이용 약관, 호출 제한, 지연 시간, 데이터 유효 기간과 한국 커버리지를 확인한다. 키를 배포 바이너리에 넣지 않는다.
- 출시 전 고정 응답으로 정상, 이상, 공개 장애, 빈 데이터, 만료, 호출 제한, 오프라인을 각각 검증한다. 자료가 불충분하면 해당 망을 UNKNOWN으로 남긴다.

## 후속 자동화

`wae --json github.com`은 Coding Agent가 진단을 읽기 위한 문법이다. v0.2에서 schema_version 1로 공개했다. 필드는 [CLI 계약](02-cli.md)을 따른다. 첫 스키마는 schema_version, target, observations, diagnosis, evidence, next_action을 포함한다. 식별자와 한국어 설명을 분리하고, 색상·진행 표시 없이 JSON 한 건만 stdout에 내보낸다. 스키마와 테스트를 확정한 뒤 옵션을 공개한다.

## 근거와 비교 대상

- [RFC 9110 · 403](https://www.rfc-editor.org/rfc/rfc9110.html#section-15.5.4) 및 [407](https://www.rfc-editor.org/rfc/rfc9110.html#section-15.5.8)에서 접근 거부와 프록시 인증을 구분한다.
- [RFC 9209](https://www.rfc-editor.org/rfc/rfc9209.html)에서 Proxy-Status의 의미와 표현을 확인한다.
- [Radar 용어집](https://developers.cloudflare.com/radar/glossary/)에서 관측 이상과 장애 기록의 차이를 확인한다.
- [netcheck](https://github.com/sphinxid/netcheck)는 계층별 연결 진단, [isitme](https://docs.rs/crate/isitme/0.6.3/source/README.md)는 화상회의 연결 문제를 다룬다. wae는 한국어 안내, 한국 기준 서비스 비교, 국내 회선에 관한 근거와 한계를 짧게 전달하는 데 집중한다.
