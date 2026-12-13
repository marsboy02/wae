# 05 · 검증 시나리오

## 판정 함수의 표 기반 테스트

숫자는 HTTP 상태다. 기준 순서는 네이버·다음·구글·Cloudflare다. 대상 열의 대시는 대상 미지정을 뜻한다. 기본적으로 대상은 별도의 다섯 번째 호스트다.

| ID | 기준 결과 | 대상 | 기대 판정 | 종료 |
|---|---|---|---|---|
| D01 | 200 302 200 204 | — | REACHABLE | 0 |
| D02 | 200 200 200 200 | 403 | ACCESS_DENIED | 1 |
| D03 | 200 200 200 200 | 407 | PROXY_AUTH | 1 |
| D04 | 200 200 200 200 | 503 | SERVICE_ERROR | 1 |
| D05 | 200 200 200 200 | 429 | HTTP_OTHER | 1 |
| D06 | DNS DNS DNS DNS | DNS | DNS_FAILURE | 1 |
| D07 | TLS DNS TIMEOUT CONNECT | — | NO_RESPONSE | 1 |
| D08 | 200 200 200 200 | TIMEOUT | TARGET_FAILURE | 1 |
| D09 | 200 200 TIMEOUT DNS | 200 | TARGET_REACHABLE_PARTIAL | 1 |
| D10 | 200 200 TIMEOUT DNS | — | PARTIAL | 1 |
| D11 | 403 403 403 403 | — | PARTIAL | 1 |
| D12 | 200 200 200 200 | 301 | REACHABLE | 0 |
| D13 | DNS DNS DNS DNS | 503 | SERVICE_ERROR | 1 |
| D14 | 200 200 200 200 | TLS | TARGET_FAILURE | 1 |
| D15 | 200 200 200 200 | DNS | TARGET_FAILURE | 1 |
| D16 | TIMEOUT TIMEOUT TIMEOUT TIMEOUT | TIMEOUT | NO_RESPONSE | 1 |

v0.2 추가 시나리오. 대상 응답에 `Proxy-Status: gw; error=http_request_denied`가 있는 경우다.

| ID | 기준 결과 | 대상 | 기대 판정 | 종료 |
|---|---|---|---|---|
| D17 | 200 200 200 200 | 403 + 거부 보고 | PROXY_DENIED | 1 |
| D18 | 200 200 200 200 | 503 + 거부 보고 | PROXY_DENIED | 1 |
| D19 | 200 200 200 200 | 407 + 거부 보고 | PROXY_AUTH | 1 |
| D20 | 200 200 200 200 | 200 + 거부 보고 | REACHABLE (충돌 신호 무시) | 0 |
| D21 | 200 200 200 200 | 403 + 깨진 헤더 | ACCESS_DENIED | 1 |

D02는 거부 주체 미상으로 표현한다. D07과 D16은 통신사 장애를 확정하지 않는다. D11의 응답 수는 4, 성공 수는 0이다. D13은 비교군 4곳 실패도 함께 알린다.

## CLI와 요청 검사

가짜 Probe 또는 주입한 http.RoundTripper를 사용한다. 실제 서비스, 회사망, 통신사 API를 호출하지 않는다.

- [ ] 인자가 없으면 네 곳, 별도 대상이면 다섯 곳만 검사한다.
- [ ] `wae WWW.NAVER.COM.`은 네 번만 요청한다. 네이버가 403이고 나머지가 200이면 ACCESS_DENIED와 비교군 3/3을 출력한다.
- [ ] `--verbose`의 앞뒤 위치가 출력에 영향을 주지 않는다. 완료 순서를 뒤집어도 표시 순서는 같다.
- [ ] URL, IP, 포트, 빈 인자, 여러 대상, 잘못된 옵션은 요청 0회, stderr, 코드 2다. 도움말은 요청 0회, 코드 0이다.
- [ ] 302의 Location으로 추가 요청이 없고 모든 응답 본문이 닫힌다.
- [ ] 지연된 가짜 요청은 context 취소로 반환한다. 개별 기한과 전체 기한을 각각 짧게 주입해 검증한다.
- [ ] 동시 실행은 시작 신호를 모은 뒤 일괄 해제하는 가짜 검사로 확인한다. 느린 CI에서 흔들리는 밀리초 단위 성능 단언은 피한다.
- [ ] 원시 오류에 가짜 인증 정보를 넣어도 stdout과 stderr에 노출되지 않는다.
- [ ] 기본 출력은 세 줄이며 상세 출력에는 그룹, 호스트, 상태, 밀리초가 있다.
- [ ] (v0.2) Proxy-Status의 프록시 이름과 details가 텍스트·상세·JSON 출력 어디에도 나오지 않는다.
- [ ] (v0.2) Proxy-Status 파서는 형식이 하나라도 틀리면 헤더 전체를 무시한다.
- [ ] (v0.2) `--json`은 stdout에 JSON 값 한 건만 쓰고, `diagnosis.exit_code`가 실제 종료 코드와 같다. 사용법 오류는 stdout이 비어 있다.

## 완료 확인

```sh
go test ./...
go vet ./...
go build ./...
go test -race ./...
```

변경한 Go 파일은 gofmt로 정리한다. race 검사에 필요한 도구가 없으면 사유를 보고한다. 외부 연결이 없어도 도움말과 테스트가 동작해야 한다. 실제 사이트의 응답 코드는 회귀 테스트의 기대값으로 고정하지 않는다.
