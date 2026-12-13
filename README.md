# wae

**왜 안 되지?** — 인터넷이나 특정 사이트가 열리지 않을 때, 한 번의 실행으로 어디까지 연결됐고 다음에 무엇을 확인할지 알려 주는 Go CLI입니다. (v0.3)

![wae tui 실행 화면: 기준 사이트, 네트워크, Git SSH, 패키지 저장소, 클라우드 API 연결 상태를 표로 보여 준다](docs/images/wae-tui.png)

## 설치와 실행

Go 1.24 이상이 필요합니다.

```sh
go install github.com/marsboy02/wae@latest   # ~/go/bin/wae 에 설치
# wae를 찾지 못하면: export PATH="$HOME/go/bin:$PATH"
```

```sh
wae                          # 기준 사이트 4곳 검사
wae github.com               # 기준 사이트와 대상 도메인 비교
wae --verbose github.com     # 호스트별 결과와 소요 시간 추가
wae --json github.com        # 결과를 JSON 한 건으로 출력 (스크립트·Coding Agent용)
wae --report github.com      # 사내 IT·고객센터에 붙여 넣을 문의용 문구 추가
wae tui                      # 실시간 점검 화면 (SSH·TCP·DNS·클라우드)
wae tui bastion.corp:22      # 내 서버를 추가해 실시간 점검
wae --help                   # 사용법 (wae tui --help도 있음)
```

저장소에서 바로 실행하려면 `go run . tui`처럼 쓰면 됩니다.

```text
$ wae github.com
github.com에서 접근 거부 응답을 받았어요.
HTTP 403 · 기준 사이트 4/4 응답 · 거부 주체 확인 불가
계정 권한을 확인하고, 회사망이라면 발생 시각과 응답 코드를 사내 IT에 전달하세요.
```

## 프록시 거부 보고 (Proxy-Status)

응답에 [RFC 9209](https://www.rfc-editor.org/rfc/rfc9209.html) `Proxy-Status` 헤더가 있고, 형식이 올바르며, `error=http_request_denied`를 명시한 경우에만 "중간 프록시가 정책 또는 설정에 따른 거부를 보고했어요"(`PROXY_DENIED`)라고 안내합니다.

| 관측 | 결과 |
|---|---|
| 비성공 응답 + 명시적 `http_request_denied` | `PROXY_DENIED` — 조직의 접근 정책 확인 권장 |
| 407 | `PROXY_AUTH` — 프록시 인증 확인 |
| 403만 관측 | `ACCESS_DENIED` — 거부 주체 미상 |
| 헤더 없음·형식 오류·성공 응답과 충돌 | 신호 무시, 기존 판정 유지 |

보고한 프록시가 회사 것이라는 보장은 없습니다. 프록시 이름과 `details` 값은 출력하지 않습니다.

## 실시간 점검 화면 (`wae tui`)

k9s처럼 터미널 전체를 쓰는 화면에서 웹 사이트와 개발용 연결(SSH·TCP 포트)을 함께 점검하고, 30초마다 다시 확인합니다.

```sh
wae tui                                  # 기본 대상만
wae tui bastion.corp:22 db.corp:5432     # 사내 서버 추가 (host:port)
wae tui 10.0.0.5:22 example.com          # IP 주소, HTTPS 대상도 가능
```

아래는 22번 포트가 막힌 네트워크를 가정한 예시입니다. 실제 화면은 맨 위 스크린샷을 보세요.

```text
wae — 왜 안 되지?   마지막 점검 14:32:12 · 자동 새로고침 30초마다 · 11/11 완료
────────────────────────────────────────────────────────────────────
인터페이스  en0 192.168.0.10
게이트웨이  192.168.0.1   VPN 보이지 않음
DNS 서버    168.126.63.1
프록시      환경 변수 없음 (브라우저·시스템 설정은 읽지 않음)
────────────────────────────────────────────────────────────────────
판정        기준 사이트 4곳에 모두 연결됐어요.
다음 행동   특정 서버는 wae tui host:port 형식으로 추가해 점검하세요.
! 22번 포트 SSH는 안 되지만 443 포트 우회 경로는 돼요. 네트워크가 22번을 막았을 수 있어요.
────────────────────────────────────────────────────────────────────
    그룹   대상                 점검  DNS     연결    결과            최근
  ● 국내   www.naver.com        HTTPS 6 ms    203 ms  HTTP 200        •••
  ● 개발   github.com           HTTPS 38 ms   225 ms  HTTP 200        •••
› ✕ 개발   github.com:22        SSH   1 ms    4000 ms TIMEOUT         •••
  ● 개발   ssh.github.com:443   SSH   81 ms   42 ms   SSH 응답        •••
  ✕ 사용자 db.corp:5432         TCP   실패    -       DNS             •••
────────────────────────────────────────────────────────────────────
github.com:22  SSH · GitHub SSH (git clone git@github.com:…)
DNS         20.200.245.247 외 1개 · 1 ms
연결        TCP 연결 실패 TIMEOUT · 4000 ms · 프록시 없이 직접 연결
안내        응답이 없어요. 방화벽이 연결을 막거나 VPN이 필요한 주소일 수 있어요.
```

| 점검 | 하는 일 |
|---|---|
| HTTPS | `https://<host>/` 첫 응답. 환경 변수 프록시를 따름 |
| TCP (`host:port`) | 포트 연결만 시도. 프록시 없이 직접 연결 |
| SSH (`host:22`) | TCP 연결 후 서버 배너(`SSH-2.0-…`)까지 확인. 인증하지 않고 아무것도 보내지 않음 |
| DNS | 모든 대상의 이름 해석 결과와 시간 |
| 내 네트워크 | 인터페이스 IPv4, 기본 게이트웨이, `/etc/resolv.conf` DNS 서버, 프록시 환경 변수(인증 정보 제거), VPN으로 보이는 인터페이스 |

키: `j/k`·`↑/↓` 이동, `g/G` 맨 위·아래, `tab`·`shift+tab` 그룹 전환, `r` 다시 점검, `a` 자동 새로고침 켜기·끄기, `?` 도움말, `q` 종료. 창 높이에 맞춰 표가 스크롤됩니다.

| 그룹 | 기본 대상 |
|---|---|
| 국내·글로벌 | 기준 사이트 4곳 (기존 CLI와 같음) |
| 네트워크 | `http://connectivitycheck.gstatic.com/generate_204`(204가 아니면 Wi-Fi 로그인 페이지 의심), `1.1.1.1:53`·`8.8.8.8:53`(외부 DNS 서버 직접 연결) |
| Git | GitHub(HTTPS·API·SSH 22·SSH 443 우회), GitLab(SSH 22·`altssh.gitlab.com:443`), Bitbucket(SSH 22·`altssh.bitbucket.org:443`) |
| 패키지 | Go 모듈 프록시, npm, PyPI, Maven Central, Docker Hub, GHCR |
| 클라우드 | AWS STS, AWS SSM(서울), GCP Compute, Azure Resource Manager, Cloudflare API |
| AI | Anthropic API, OpenAI API |

API 서버(클라우드·AI·Docker Hub·GitHub API, 직접 추가한 `*.amazonaws.com`·`*.googleapis.com`·`*.azure.com`)는 인증 없이 요청하면 4xx가 정상이라 HTTP 응답만 오면 연결 성공으로 봅니다. 다른 리전은 `wae tui ssm.us-east-1.amazonaws.com`처럼 추가하세요.

여러 줄을 함께 봐야 알 수 있는 단서도 보여 줍니다.
- Wi-Fi 로그인 페이지(캡티브 포털)가 HTTP를 가로채는 것 같을 때
- SSH 22번은 실패하고 443 우회 경로는 될 때 (`~/.ssh/config` 설정 안내)
- SSH 22번은 실패하고 AWS SSM은 될 때 (Session Manager 안내)
- 외부 DNS 서버(53번) 직접 연결이 모두 막혔을 때
- 프록시 환경 변수가 있어 HTTPS와 TCP·SSH 결과가 다를 수 있을 때
- 직접 추가한 사내 주소의 이름을 찾지 못하고 VPN도 보이지 않을 때

자동 새로고침은 30초마다 약 28곳에 요청을 한 번씩 보냅니다. 필요 없으면 `a`로 끄세요.

## 문의용 문구 (`--report`)

결과 아래에 복사해 전달할 수 있는 기록을 덧붙입니다. `--verbose`와 함께 쓰면 요약, 상세 표, 문의용 문구 순서입니다. `--json`에서는 무시됩니다.

```text
[연결 문의용 기록] 아래 내용을 복사해 전달하세요.
발생 시각: 2026-12-13 14:32:05 KST (+09:00)
요약: github.com에서 접근 거부 응답을 받았어요. (ACCESS_DENIED)
대상: github.com — HTTP 403
기준 사이트: 4곳 중 4곳 응답, 4곳 연결 성공
  - 국내 www.naver.com: HTTP 200
  - 국내 www.daum.net: HTTP 200
  - 글로벌 www.google.com: HTTP 200
  - 글로벌 www.cloudflare.com: HTTP 200
확인 범위: 터미널에서 각 사이트의 첫 HTTP 응답까지만 확인했어요 (wae 0.3). 브라우저 결과와 다를 수 있고, 거부 주체나 장애 구간은 확인하지 못했어요.
```

담는 정보는 로컬 발생 시각, 호스트명, HTTP 상태 또는 오류 종류, 기준 사이트 결과뿐입니다. 응답 본문, 프록시 이름·details, 원시 오류, IP 주소는 넣지 않습니다. wae는 이 문구를 어디에도 보내지 않으며 공유는 사용자가 직접 합니다.

## JSON 출력

`--json`은 stdout에 JSON 객체 하나만 씁니다. `--verbose`는 무시되고, 사용법 오류는 지금처럼 stderr 텍스트와 종료 코드 2입니다.

```json
{
  "schema_version": 1,
  "tool": "wae/0.3",
  "target": "github.com",
  "observations": [
    {"host": "www.naver.com", "group": "domestic", "target": false,
     "status": 200, "failure": null, "elapsed_ms": 24, "proxy_denied": false}
  ],
  "diagnosis": {"id": "ACCESS_DENIED", "exit_code": 1, "message": "github.com에서 접근 거부 응답을 받았어요."},
  "evidence": "HTTP 403 · 기준 사이트 4/4 응답 · 거부 주체 확인 불가",
  "next_action": "계정 권한을 확인하고, 회사망이라면 발생 시각과 응답 코드를 사내 IT에 전달하세요."
}
```

- `group`: `domestic`, `global`, `target`(기준 사이트가 아닌 대상)
- `status`와 `failure`는 둘 중 하나만 값이 있고 나머지는 `null`
- `diagnosis.id`는 기계용 식별자, `message`·`evidence`·`next_action`은 사람용 한국어 문장

## 네트워크 요청 대상

| 그룹 | 호스트 |
|---|---|
| 국내 | www.naver.com, www.daum.net |
| 글로벌 | www.google.com, www.cloudflare.com |
| 대상 | 직접 입력한 도메인 (선택) |

- 각 호스트의 `https://<호스트>/`에 `GET` 요청을 동시에 한 번씩 보냅니다. 재시도하지 않습니다.
- 전체 5초, 호스트당 4초 안에 끝납니다.
- 시스템 DNS와 환경 변수(`HTTPS_PROXY` 등)에 설정된 프록시를 거칩니다.
- 결과를 수집하거나 저장하지 않습니다. 출력에 대상 도메인이 나오므로 공유 전에 확인하세요.

## 진단 한계

- 첫 HTTP 응답까지만 확인합니다. 리다이렉트를 따라가지 않고 본문도 읽지 않으므로, HTTP 200이어도 차단 안내 페이지일 수 있습니다.
- 403, TLS 오류, 시간 초과만으로 회사 차단이나 통신사 장애를 판단하지 않습니다.
- 모든 사이트가 실패해도 기기·공유기·사내망·통신사 중 어느 구간이 원인인지 확정하지 않습니다.
- 브라우저 전용 프록시(PAC), 로그인, 확장 프로그램 설정과 결과가 다를 수 있습니다.

## 종료 코드

| 코드 | 의미 |
|---|---|
| 0 | 모두 연결됨(REACHABLE) 또는 도움말 |
| 1 | 실패, 부분 이상, 접근 제한, 불확실한 결과 |
| 2 | 잘못된 인자 또는 내부 오류 |

## 개발

```sh
go test ./...        # 외부 네트워크 없이 실행됩니다
go test -race ./...
go vet ./...
```

기획·설계 문서는 [docs/](docs/README.md)에 있습니다. 판정 규칙은 [03](docs/03-diagnosis.md), CLI 계약은 [02](docs/02-cli.md), TUI는 [08](docs/08-tui.md)을 보세요.
