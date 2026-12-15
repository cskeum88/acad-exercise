# 캠퍼스 이동수단 공유 시스템 — ACAD 실습

캠퍼스에서 주변 이동수단(전동킥보드 · 전기자전거 · 셔틀버스)을 빨리 찾고, 킥보드와 자전거는 예약 · 결제 · 이용 · 반납까지 하는 서비스입니다.

이 저장소는 **ACAD(Architecture-Centric AI-native Development) 방법론 교육용 실습**입니다. 아키텍처를 좌우하는 요구사항을 먼저 정하고, 그 설계를 코딩 에이전트에게 지침으로 넘겨 구현까지 가는 흐름을 처음부터 끝까지 담았습니다. 설계와 검사에 쓴 도구는 [ACAD-MCP](https://cskeum88.github.io/acad/)입니다.

```
설계 문서 5종  →  에이전트 지침(CLAUDE.md)  →  단계별 구현 ①~⑤  →  테스트로 완료 증명  →  회고
```

## 무엇을 보면 되나

처음 보는 분은 위에서부터 차례로 읽으면 됩니다.

| 순서 | 문서 | 내용 |
|---|---|---|
| 0 | [회고 요약](https://cskeum88.github.io/acad-exercise/retro/core.html) · [상세](https://cskeum88.github.io/acad-exercise/retro/) | 전체 흐름을 한 번에 — 10분 요약 13장, 참고용 상세 40장 (원본 `docs/retro/`) |
| 1 | [docs/arch-story.md](docs/arch-story.md) | 아키텍처 스토리 — 시스템 정의, 범위, 시나리오 S1~S13, 가정 |
| 2 | [docs/architecture-drivers.md](docs/architecture-drivers.md) | 아키텍처 드라이버 — 기능 드라이버, 품질 속성(P0 4개), 제약사항 |
| 3 | [docs/architecture.md](docs/architecture.md) | 아키텍처 합성 — 설계 관심사별 결정, Module · C&C · Allocation 뷰 |
| 4 | [docs/validation-report.md](docs/validation-report.md) | 아키텍처 검증 — 유틸리티 트리, 전술, 리스크, ADR 10개 |
| 5 | [docs/implementation-plan.md](docs/implementation-plan.md) | 구현 계획 — Walking Skeleton, 구현 순서, 포트와 HTTP API, 테스트 원칙 |
| 6 | [CLAUDE.md](CLAUDE.md) | 설계 원칙을 옮긴 코딩 에이전트 지침 |
| 7 | [docs/code-review.md](docs/code-review.md) | ④ 단계 뒤 받은 코드 리뷰 — 결제 · 예약 결함 4건, 반영은 커밋 `29d700a` |
| 8 | [docs/demo-script.md](docs/demo-script.md) | 시나리오 S1~S13 시연 대본 |

설계 문서의 다이어그램은 [설계 다이어그램 모음](https://cskeum88.github.io/acad-exercise/diagram-preview.html)에 그림으로 모아 두었습니다.

## 시스템 한눈에

Go 모듈러 모놀리스 1개 + PostgreSQL + Caddy(HTTPS)를 Docker Compose로 한 서버에 올립니다. 외부 연동은 포트(인터페이스) 뒤에 두고, 실제 어댑터와 대역(시연 · 테스트용 가짜 구현)을 짝으로 만들었습니다.

```mermaid
graph TB
    CLIENT[클라이언트 - 학생 모바일 웹, 관리자 웹]
    UNIT[셔틀 GPS 단말]

    subgraph APP[캠퍼스 이동수단 공유 시스템 - 모듈러 모놀리스]
        INB[진입점 - HTTP API, 인증, 감사 경계, 외부 수신, 스케줄러]
        subgraph DOMAIN[도메인 모듈]
            ADMIN[관리 - 기기, 강제 종료, 대시보드]
            LOC[위치 정보 - 셔틀, 조회 스냅샷]
            CORE[핵심 거래 - 대여, 결제, 이용자]
            COMMON[공통 - 감사, 운영 규칙]
        end
        BND[외부 연동 경계 - 포트 5개, 어댑터 실제 / 대역]
    end

    EXT[외부 시스템 - 학교 SSO, 토스페이먼츠]
    DB[(PostgreSQL)]
    RULE[운영 규칙 파일 - rules.toml]

    CLIENT --> INB
    UNIT -->|위치 전송| INB
    EXT -->|토스 웹훅| INB
    INB --> ADMIN
    INB --> LOC
    INB --> CORE
    ADMIN --> CORE
    ADMIN --> COMMON
    LOC -->|이용 가능 기기 읽기| CORE
    CORE --> COMMON
    LOC --> COMMON
    DOMAIN -->|포트로만 의존| BND
    BND --> EXT
    BND --> DB
    BND -->|읽기| RULE
```

핵심 결정 몇 가지:

| 문제 | 결정 |
|---|---|
| 같은 기기를 두 사람이 동시에 예약 | DB 조건부 고유 제약(진행 중인 대여는 기기마다 1건, 학생마다 1건)으로만 판정 |
| 결제 응답이 중간에 끊김 | 결제 장부에 먼저 기록 → 토스 호출, 1분마다 토스에 조회해 맞춤(대사), 멱등키 |
| 2천 명이 동시에 주변 조회 | 2초마다 새로 만드는 메모리 목록에서만 응답, 요청 처리 중 DB 호출 없음 |
| 요금 · 시간 규칙 변경 | 코드가 아니라 `rules/rules.toml`에서. 진행 중인 대여는 예약 때 복사한 규칙으로 계산 |
| 의존 방향 위반 | `make arch`가 architecture.md의 의존 규칙을 import 목록과 대조 |

## 실행하기

### 준비물

| 도구 | 쓰는 곳 |
|---|---|
| Docker (Compose v2.24 이상) | 서버 실행, 테스트 DB, 부하 테스트 |
| Go 1.25 | `make test` · `lint` · `arch` · `cover` |
| Node.js 22 이상 | 화면 빌드, `make typecheck`, e2e |
| Google Chrome | `make e2e` · `make rehearsal` (Playwright가 설치된 Chrome을 씀) |

### 띄우기

```sh
make up      # caddy + app + db + 셔틀 시뮬레이터
make down    # 내리기
```

| 화면 | 주소 | 계정 |
|---|---|---|
| 학생 | https://localhost | 학생 A~D 중 고르기, 비밀번호 `demo1234` |
| 관리자 | https://localhost/admin/ | 관리자, 비밀번호 `demo1234` |

- 로컬 인증서를 쓰므로 처음 접속할 때 브라우저가 경고를 띄울 수 있습니다.
- 관리자 화면은 교내 IP 대역에서만 열립니다. 이 PC에서는 사설 대역이 허용되어 있습니다(`ADMIN_ALLOWED_CIDRS`).
- 기기 실물이 없어도 됩니다. 스캔 창의 "QR 모의 인증"으로 예약한 기기의 QR을 찍은 것으로 처리합니다.
- 시연 순서는 [docs/demo-script.md](docs/demo-script.md), 실제 서버에 올리는 방법은 [deploy/server/README.md](deploy/server/README.md)에 있습니다.

### 지금 대역으로 돌아가는 것

외부 연동이 하나도 준비되지 않은 상태에서 전체 흐름을 시연하도록 만들었습니다.

| 연동 | 지금 | 실제로 바꾸는 때 |
|---|---|---|
| 로그인 | 시연용 가짜 로그인 | 학교 SSO 연동 승인 뒤 |
| 결제 | 가짜 결제창 (토스 테스트 키를 넣으면 토스 테스트 결제) | 가맹 심사 뒤 실결제 키 |
| 지도 | 가상 캠퍼스 지도 | 지도 API 키를 받은 뒤 |
| 셔틀 위치 | 시뮬레이터 | 셔틀 단말 전송 방식 확인 뒤 |

`APP_MODE=prod`에서는 대역이 하나라도 켜져 있으면 서버가 시작하지 않습니다.

## 검사와 테스트

단계별 완료 기준은 [docs/implementation-plan.md](docs/implementation-plan.md) 2.2절 · 2.5절, 테스트 작성 원칙은 4절에 있고, 근거는 ASR과 ADR입니다. 동시 예약과 결제 일치 테스트는 대역 DB가 아니라 실제 PostgreSQL로 돌립니다.

| 명령 | 하는 일 |
|---|---|
| `make test lint typecheck arch` | 단계마다 완료 보고 전에 돌리는 기본 검사 (Go 테스트 · gofmt와 go vet · 화면 tsc · 의존 규칙) |
| `make cover` | 문장 커버리지 (대상 `internal/` 전체, 기준 80%) |
| `make e2e` | 실제 Chrome으로 Walking Skeleton · 관리자 · 셔틀 시나리오, 관리자 접속지 제한 확인 |
| `make rehearsal` | 시간 값을 줄인 규칙으로 S1~S13을 휴대폰 화면 크기로 끝까지 (빌드 빼고 약 3분) |
| `make load` | 학생 2천 명의 주변 조회 폴링 (k6, `make up` 상태에서) |
| `make server-kit` | 서버 설치 키트를 이 PC에 따로 띄워 HTTPS · DB 비공개 · 교외 403 등 확인 |

e2e와 리허설은 외부로 나가는 길이 없는 망에서 돌아, 외부 연동 없이 전체 흐름이 재현되는지도 함께 확인합니다.

### 측정 결과 (개발 PC 기준)

| 항목 | 목표 | 결과 |
|---|---|---|
| 주변 조회 응답, 2천 명 | 95%가 1초 이내 | p95 2.91ms, 실패 0건 |
| 같은 기기 동시 예약 100건 | 성공 정확히 1건 | 1건 |
| QR → 이용 시작 | 2초 이내 | 약 0.6초 |
| 다른 학생 목록에 반영 | 10초 이내 | 약 4.8초 |
| 문장 커버리지 | 80% | 85.8% |
| 의존 규칙 위반 | 0건 | 0건 |

실제 서버 사양에서는 서버를 확보한 뒤 같은 명령으로 다시 잽니다.

## 폴더 구조

| 폴더 | 내용 |
|---|---|
| `cmd/` | 서버, 셔틀 시뮬레이터, 셔틀 단말 등록 도구 |
| `internal/` | 도메인 모듈(`rental` `payment` `user` `query` `shuttle` `admin` `audit` `rules`), 진입점(`entry`), 포트(`port`), 어댑터(`adapter`) |
| `migrations/` | DB 스키마 |
| `rules/` | 운영 규칙 파일(요금 · 시간) |
| `web/` | 학생 화면 · 관리자 화면 (React + TypeScript + Vite) |
| `deploy/` | Docker Compose, Caddy 설정, 서버 설치 키트 |
| `test/` | e2e · 리허설(Playwright), 부하(k6), 서버 키트 시험 |
| `tools/archcheck/` | 의존 규칙 검사기 |
| `docs/` | 설계 문서 5종, 코드 리뷰, 시연 대본, 회고 발표자료 |

`CLAUDE.md` · `AGENTS.md` · `GEMINI.md`는 같은 내용의 코딩 에이전트 지침입니다(Claude Code · Codex · Gemini CLI용). `.harness-state.json`은 ACAD 단계 진행 기록입니다.

## 발표자료 보기

웹에서 바로 볼 수 있습니다(GitHub Pages).

| 자료 | 주소 |
|---|---|
| 회고 요약 (13장 · 10분) | https://cskeum88.github.io/acad-exercise/retro/core.html |
| 회고 발표자료 상세 (40장) | https://cskeum88.github.io/acad-exercise/retro/ |
| 설계 다이어그램 모음 | https://cskeum88.github.io/acad-exercise/diagram-preview.html |
| ACAD-MCP 소개 (이 실습에 쓴 도구) | https://cskeum88.github.io/acad/ |

받아서 열 때는 이렇게 합니다.

```sh
git clone https://github.com/cskeum88/acad-exercise.git
open acad-exercise/docs/retro/core.html     # 요약. 상세는 index.html · Windows는 start, Linux는 xdg-open
```

← → 키나 클릭으로 넘기고, N은 발표자 노트입니다. 주소 끝에 `?print`를 붙여 인쇄하면 PDF로 저장할 수 있습니다. 이미지가 `docs/retro/img/`에 있으므로 폴더째 옮겨야 합니다.

## 라이선스

[MIT](LICENSE). ACAD 방법론 자체(스킬 · 도구)는 이 저장소에 들어 있지 않습니다.
