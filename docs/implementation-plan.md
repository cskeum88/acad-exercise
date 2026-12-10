# 구현 계획: 캠퍼스 이동수단 공유 시스템

> 입력: docs/arch-story.md, docs/architecture-drivers.md, docs/architecture.md(Refined Architecture 반영본), docs/validation-report.md
>
> 변경 이력: 2026-12-10 Stage 5 작성 — Walking Skeleton, 4주 구현 순서, 컴포넌트 간 인터페이스, 시연 범위와 완료 기준을 확정. 의존 규칙 검사는 직접 만든 검사로 결정.
>
> 변경 이력: 2026-12-10 ⑤ 완성·배포 반영 — 외부 전제가 없어 범위를 조정(2.2 아래 결정), QR 스캔 창과 QR 주소로 들어올 때의 동작(3.7), 서버 설치 키트와 설정(3.1, 3.9), 리허설·부하·외부 차단 시험(4절), Phase 1 완료 기준의 현재 상태(2.5).
>
> 변경 이력: 2026-12-10 시연용 QR 모의 인증 추가(3.7). HTTP API·상태·포트는 그대로다.
>
> 이 문서는 코딩 에이전트가 순서대로 구현할 때 입력으로 쓴다. 설계 판단의 근거는 위 네 문서에 있다. 여기서는 무엇을 어떤 순서로, 어떤 약속에 맞춰 만드는지만 다룬다.
>
> Phase 1은 테스트 계정으로 하는 **시연용 MVP**다(AD-CON011). 실제 학생에게 여는 것은 Phase 2의 "실서비스를 열기 전에 꼭 할 일"을 마친 뒤다.

## 0. 개발을 시작하기 전에 확인할 것

Stage 4 조건부 승인에 붙은 조건이다. 답이 늦어도 오른쪽 대안으로 시작할 수 있으므로, 답을 기다리느라 개발을 멈추지 않는다.

| # | 확인할 것 | 누가 | 언제까지 | 답이 없거나 안 되면 |
|---|---|---|---|---|
| 1 | 서버 외부 접속, 도메인, 서버 사양, 교내 IP 대역 (A1, A6) | 개발자 → 전산실 | 개발 시작 전 | AWS에서 시작 |
| 2 | 기기 수, 자전거 종류, 요금 (A9, A13) | 개발자 → 운영 담당자 | 개발 시작 전 | 임시값으로 시작 (3.8의 임시값) |
| 3 | 학교 SSO 연동 (A2) | 개발자 → 전산실 | 1주차 초 | 가짜 로그인으로 시연 |
| 4 | 토스 테스트 키, 주문번호로 조회할 수 있는 키 종류 (A3) | 개발자 | 1주차 초 | 가짜 결제창으로 시연 |
| 5 | 셔틀 단말 전송 방식 (A4) | 개발자 → 셔틀 운영 담당 | 1주차 초 | 시뮬레이터로 시연 |

## 1. Walking Skeleton (가장 얇은 뼈대)

> 화면부터 DB까지 모든 층을 한 번 관통하는 가장 얇은 구현이다. 학생에게 내놓지 않는다. 학생에게 내놓기 전에 구조가 실제로 맞물리는지 확인하는 용도다.

### 대상 시나리오

1. 학생 A와 B가 가짜 로그인을 한다.
2. 둘 다 기기 목록을 본다. 지도 없이 목록만 보여 준다.
3. A가 킥보드 1번을 예약하고 가짜 결제창에서 "성공"을 누른다.
4. A의 예약이 확정된다. 화면에 예약한 기기(예: K0001)가 보이고, A는 "이용 시작" 버튼 하나로 이용을 시작한 뒤 반납한다. 번호를 다시 입력하지 않는다.
5. 그동안 B의 목록에서 1번이 사라졌다가, 반납한 뒤 다시 나타난다.

> 2026-12-10 결정 (사용자): ③ 핵심 거래는 가짜 결제로 진행한다. 실제 토스 테스트 결제(②의 남은 완료 기준)는 뒤로 미룬다. 시연이 실감 나도록 ⑤의 네이버 지도 전에 가상 캠퍼스 2D 지도(화면 안의 그림)와 "가까운 기기 찾기"를 먼저 넣는다. 가까운 기기 계산은 브라우저에서 한다(C5: 학생 위치는 서버로 보내지 않는다). 시연 모드에서는 가상 캠퍼스 안의 "내 위치"를 지도에서 찍어 옮길 수 있고, 반납 위치도 그 자리로 기록한다(source `map`). 가상 지도 단계에서는 브라우저 GPS를 읽지 않는다(가상 캠퍼스 밖의 실제 위치는 쓸모가 없고, 위치 동의 전에 위치를 묻지 않기 위해서다). 실제 GPS는 ⑤의 실제 지도와 함께 붙인다. 추가 요금을 짧게 시연하려면 운영 규칙 파일의 시간 값을 줄인다(예: 선결제 1분, 추가 요금 단위 1분, 유예 0분, 최대 3분). 30초 안에 새 예약부터 적용된다.

> 2026-12-10 변경 (사용자 결정): 뼈대에서는 기기 앞에 있는지 확인하지 않고 버튼만 둔다. ⑤에서 QR 카메라가 들어오면 같은 버튼이 QR 스캔을 열어 예약한 기기인지 확인한다(S4, F09는 그대로). 카메라를 쓸 수 없을 때만 기기 번호를 입력한다.

### 관통하는 아키텍처 경로

```text
휴대폰 브라우저 (React)
  → Caddy (HTTPS)
  → Go 서버: 인증 미들웨어 → HTTP API → 대여 → 결제 → 결제 포트 → 가짜 결제 어댑터
  → PostgreSQL (진행 중인 대여의 고유 제약으로 이중 예약 판정)

스케줄러 (같은 실행 단위)
  1분마다: 결제 대사 → 토스(가짜)에 조회 → 대여에 확정 통지
  2초마다: 조회가 대여를 읽어 메모리 목록을 새로 만듦

브라우저 5초 폴링 → 조회의 메모리 목록에서만 응답 (DB를 읽지 않음)
```

### 구현 범위 (최소)

| 부분 | 뼈대에서 만드는 것 | 나중에 |
|---|---|---|
| 화면 | 로그인 → 목록 → 예약 → 결제 → 이용 시작 → 반납 | 지도, QR 카메라, 관리자 화면 |
| 대여 | 예약(DB 고유 제약), 이용 시작, 반납 | 시간 초과 처리, 고장 신고, 추가 요금 |
| 결제 | 장부 기록, 승인 요청, 1분 대사 | 환불, 미납 |
| 조회 | 2초마다 목록 만들기, 5초 폴링 | 셔틀 위치 |
| 운영 규칙 | 파일에서 요금 읽기 | 30초마다 다시 읽기, 범위 검사 |
| 외부 연동 | 가짜 로그인, 가짜 결제창(성공, 응답 없음) | 실제 SSO와 토스 |
| 배포 | 개발자 PC에서 Docker Compose로 실행 | 전산실 서버 |

모듈 폴더 8개와 포트 5개의 자리(3.1 폴더 구조)는 처음부터 모두 만든다. 비어 있는 모듈도 폴더와 패키지 선언은 둔다.

### 완료 기준

1. `docker compose up` 한 번으로 실행되고, **외부 연결 없이** 위 시나리오를 끝까지 진행할 수 있다. 이 흐름을 Playwright 테스트 하나로 자동 확인한다.
2. **이중 예약 (AD-I001)**: 같은 기기에 동시에 100건을 예약하면 정확히 1건만 성공한다. 한 학생이 두 기기를 동시에 예약해도 1건만 성공한다. 실제 PostgreSQL에 연결해 테스트한다.
3. **결제 일치 (AD-I002)**: 가짜 결제창에서 "응답 없음"을 골라도 대사가 예약을 확정한다. 시계 대역으로 시간을 앞당겨 테스트한다.
4. **목록 반영 (AD-U002)**: B의 목록에서 약 7초 안에 1번이 사라진다. 2천 명 부하 테스트(AD-P001)는 4주차에 한다.

### 바로 이어서 할 것

- 의존 규칙 자동 검사를 설정하고, 일부러 넣은 위반을 잡아내는지 확인한다(5절).
- 토스 테스트 모드를 연결한다(R002).

**목표 기간**: 1주차 안.

## 2. 의존성 기반 구현 순서

### 2.1 순서 그림

```mermaid
---
config:
  look: classic
  layout: dagre
---
graph LR
    WS["① 뼈대 - 1주차"] --> BASE["② 기반 - 1주차"]
    BASE --> CORE["③ 핵심 거래 - 2주차"]
    BASE --> SHUT["④-a 셔틀 - 3주차, 2주차 병행 가능"]
    CORE --> ADM["④-b 관리 - 3주차"]
    CORE --> FIN["⑤ 완성·배포 - 4주차"]
    SHUT --> FIN
    ADM --> FIN
    FIN --> P2["Phase 2 - 실서비스 준비"]
```

화살표는 "앞 단계가 있어야 뒤 단계를 만들 수 있다"는 뜻이다. 셔틀은 핵심 거래와 따로 움직이므로, 코딩 에이전트로 2주차에 핵심 거래와 나란히 만들어도 된다.

### 2.2 Phase 1 — 시연 MVP (4주)

| 단계 | 주 | 만드는 것 | 피처 | 앞 단계에 기대는 이유 | 완료 기준 |
|---|---|---|---|---|---|
| ① 뼈대 | 1주차 | 1절의 Walking Skeleton | F01(가짜 로그인), F03(목록만), F06, F09(버튼으로 시작, 기기 확인은 ⑤), F11(위치 없이) | — | 1절 완료 기준 4개 |
| ② 기반 | 1주차 | 의존 규칙 검사(`make arch`). 토스 테스트 모드 어댑터. 운영 규칙(30초마다 다시 읽기, 범위 검사, DB 저장, 재시작 시 복원). 이용자(위치 동의, 면허 확인 기록). 예약 자격 검사의 틀. 감사 경계와 접근 기록. 실서비스 모드 시작 차단. 시연 로그인 비밀번호 | F02, F22(기록), F25, F26, F29, F34(일부), F35(화면 제외) | 뼈대의 폴더와 포트 위에 얹는다 | 일부러 넣은 규칙 위반을 검사가 잡아낸다. 토스 테스트 결제 1건이 승인·조회·취소된다. 범위 밖 값이 든 파일은 거부되고, 재시작해도 마지막 정상 규칙으로 동작한다. 실서비스 모드에 대역이 켜져 있으면 서버가 시작하지 않는다 |
| ③ 핵심 거래 | 2주차 | 예약 3단계 만료(결제 대기 3분, 승인 확인 중 최대 5분, 확정 후 5분)와 환불. 대사 완성(인증만 된 결제의 재승인, 웹훅 신호, 5분 넘으면 "확인 필요"). 기기 상세 보기. 이용 중 화면. 반납 위치 기록과 추가 요금. 미납과 미납 결제. 고장 신고와 환불. 예약 자격 검사 완성 | F05, F07, F10, F11, F12, F21, F30, F31, F34 | 요금은 운영 규칙에서, 자격은 이용자에서 읽는다 | 요금 경계값(35·36·40·41분, 2시간, 3시간) 테스트 통과. 만료 3가지를 시계 대역으로 확인. 응답 유실과 토스 실패를 재현해도 5분 안에 해소되고 이중 결제 0건. 미납이 있으면 예약이 거부된다 |
| ④-a 셔틀 | 3주차 (2주차 병행 가능) | 셔틀 위치 수신(단말 키 확인, 3.6). 단말 시뮬레이터. 도착 예상 계산. 끊김 표시. 조회 목록에 셔틀 추가. 노선·정류장은 개발자가 미리 넣은 데이터 | F04, F23, F24 | 기반의 조회 모듈과 폴링 위에 얹는다 | 시뮬레이터가 보낸 위치가 10초 안에 화면에 반영된다. 시뮬레이터를 멈추면 "위치 정보 지연"이 표시된다. 등록되지 않은 키는 거부된다 |
| ④-b 관리 | 3주차 | 관리자 화면: 기기 등록(QR·번호 발급), 위치 지정, 상태 변경, 강제 종료, 대시보드, "확인 필요" 결제 처리, 현재 규칙과 파일 오류 표시. 보관 기간이 지난 반납 위치 파기. 사고 때 영향받은 학생 산출(API만). Caddy의 교내 IP 제한 | F14, F15, F16, F18, F19, F20(산출), F22(파기), F32, F33, F35(화면) | 관리는 핵심 거래를 통해서만 상태를 바꾼다 | 교외 IP에서 관리자 주소가 거부된다. 관리자 요청 기록 누락 0건. 2시간 넘은 이용이 1분 안에 관리자 화면에 나타난다. 보관 기간이 지난 위치가 파기된다 |
| ⑤ 완성·배포 | 4주차 | 네이버 지도. QR 카메라 인식. 실제 SSO(승인되면). 2천 명 부하 테스트(k6). 전산실 서버(안 되면 AWS) 배포. 시연 리허설 | F01(실제 SSO), F03(지도), F09(QR 카메라), F27, F28. F09: "이용 시작" 버튼이 QR 스캔을 열고, 카메라를 쓸 수 없으면 번호 입력 | 모든 기능이 있어야 부하를 잴 수 있다 | 2.5의 Phase 1 완료 기준 전부 |

시연 대상 피처 32개가 모두 위 표에 들어 있다. F08, F13, F17은 Phase 2다.

> 2026-12-10 결정 (사용자): ⑤를 시작할 때 0절의 외부 전제(서버·도메인, SSO, 토스 키)와 네이버 지도 키가 하나도 준비되지 않았다. 그래서 ⑤는 이렇게 한다.
> - 가상 캠퍼스 지도와 가짜 로그인을 그대로 쓴다. 네이버 지도(F03의 지도, F28)와 실제 SSO(F01, F27)는 전제가 갖춰지면 붙인다. 실제 GPS도 네이버 지도와 함께 붙인다.
> - 배포는 이 PC의 시연 스택과 서버 설치 키트(`deploy/server`)까지 한다. 실제 서버에서 HTTPS로 접속하는 확인(2.5 "배포")은 서버와 도메인을 받은 뒤 키트로 한다.
> - QR 인식은 jsQR 라이브러리를 쓴다. 2.4의 기능은 넣지 않는다.
> - S13(자동으로 풀리지 않은 결제 불일치)을 일부러 만드는 시연 버튼은 만들지 않는다. 처리 흐름은 자동 테스트로 보이고, 시연에서는 관리자 화면의 "확인 필요 결제" 목록만 연다.

### 2.3 매주 점검 (R001)

매주 마지막 날에 아래 표로 진행 상황을 점검한다. 밀린 것을 어떻게 처리할지는 그때 사람이 정한다.

| 점검 시점 | 이때 되어 있어야 할 것 |
|---|---|
| 1주차 끝 | ① 뼈대와 ② 기반의 완료 기준 |
| 2주차 끝 | ③ 핵심 거래의 완료 기준 (셔틀을 병행했다면 ④-a도) |
| 3주차 끝 (4주차 점검) | ④-a 셔틀과 ④-b 관리의 완료 기준. 미뤄 둔 기능(2.4)을 넣을지 결정 |
| 4주차 중간 | 서버 배포 완료, 시연 리허설 1회 |

**밀렸을 때 끝까지 지킬 것** (R001): 찾기 → 예약 → 결제 → QR → 반납 흐름, 이중 예약 방지, 결제 일치, 운영 규칙 파일. 이것들을 먼저 끝내고, 나머지는 점검 때 Phase 2로 넘길지 정한다.

### 2.4 시간이 남으면 넣을 기능

4주차 점검(3주차 끝) 때 여유가 있으면 1번과 2번을 넣는다. 둘 다 작고, 어차피 실서비스 전에 만들어야 하는 기능이다.

| 순서 | 기능 | 크기 | 넣으면 없어지는 리스크 |
|---|---|---|---|
| 1 | 예약 직접 취소 (F08) | 작음 — 이미 만드는 자동 취소·환불을 버튼으로 부른다 | R011 (고장 신고를 취소처럼 씀) |
| 2 | 하루 예약 제한 (F34의 나머지) | 작음 — 예약 자격 검사에 조건 하나, 운영 규칙에 항목 하나를 더한다 | R014 (결제 없이 반복 예약) |
| 3 | 셔틀 노선 등록 화면 (F17) | 중간 — 관리자 화면과 정류장 입력 | 없음 |

### 2.5 Phase 1 완료 기준

**범위**: 피처 32개, 시나리오 S1~S13 전부를 테스트 계정으로 시연한다. S2 셔틀은 시뮬레이터로 보여 준다.

| 확인할 것 | 기준 | 관련 목표 |
|---|---|---|
| 시연 흐름 | 휴대폰 브라우저로 S1~S13 완주 | 전체 |
| 이중 예약 | 같은 기기에 동시 100건 중 성공 1건. 한 학생이 두 기기를 동시에 예약해도 1건 | AD-I001 |
| 결제 일치 | 응답 유실과 토스 실패를 재현해도 5분 안에 해소, 이중 결제 0건 | AD-I002 |
| 조회 속도 | 2천 명 부하에서 95%가 1초 이내 | AD-P001 |
| 외부 없이 실행 | 외부를 모두 끊고 S1~S6, S10~S12 완주 | AD-T001 |
| 시간 처리 | 3분·5분·2시간 초과를 1분 안에 처리 | AD-I003 |
| 요금 | 경계값(35·36·40·41분, 2시간, 3시간) 정확 | AD-I004 |
| 규칙 파일 | 1분 안에 반영, 범위 밖 값 거부, 재시작해도 유지 | AD-M003 |
| 화면 반영 | 다른 학생의 예약이 10초 안에, 셔틀이 10초 안에 반영 | AD-U002, AD-P002 |
| 접근 기록 | 관리자 요청 기록 누락 0건 | AD-S003 |
| 배포 | 전산실 서버(안 되면 AWS)에서 HTTPS로 접속 | AD-CON003 |
| 테스트 | 코드의 80% 이상이 테스트로 실행됨 (4절) | — |

**⑤를 마친 상태 (2026-12-10)**

| 확인할 것 | 무엇으로 확인했나 | 상태 |
|---|---|---|
| 시연 흐름 | `make rehearsal`: 휴대폰 화면(Pixel 7 크기)으로 학생 4명과 관리자가 동시에 S1~S6, S8~S12를 돈다. 시간 값만 줄인 규칙(결제 제한·예약 유지 1분, 선결제 1분, 최대 2분)으로 실제 시계를 기다린다 | 충족. S7은 가짜 로그인으로 대신한다(첫 로그인 계정 생성과 위치 동의는 확인). S13은 자동 테스트와 목록 열기만 |
| 이중 예약 | Go 테스트, 실제 PostgreSQL, 동시 100건 | 충족 (③) |
| 결제 일치 | Go 테스트, 응답 유실·실패·지연·인증만 됨 주입. 코드 리뷰(docs/code-review.md) 회귀 테스트 포함 | 충족 |
| 조회 속도 | `make load`: k6로 2천 명이 5초마다 폴링. 95%가 2.9ms, 실패 0건, 6만 4천 건. 응답 1건 약 640바이트(압축), 초당 400건이면 약 2Mbps | 개발자 PC(12코어)에서 충족. 서버 사양(4코어, A6)에서는 서버를 받은 뒤 같은 명령으로 다시 잰다 |
| 외부 없이 실행 | `make e2e`와 `make rehearsal`은 바깥으로 나가는 길이 없는 망(`deploy/docker-compose.offline.yml`)에서 돈다. 리허설은 브라우저 요청이 서버 밖으로 나가지 않았는지도 센다 | 충족 |
| 시간 처리 | Go 테스트(시계 대역) + 리허설(실제 시계로 결제 제한·예약 유지·최대 이용 초과) | 충족 |
| 요금 | Go 표 테스트 | 충족 (③) |
| 규칙 파일 | Go 테스트 | 충족 (②) |
| 화면 반영 | e2e: 다른 학생의 예약이 약 5초 뒤 반영, 셔틀 이동 | 충족 |
| 접근 기록 | Go 테스트: 관리자 API 요청 수와 기록 수가 같다 | 충족 (④) |
| 배포 | `make server-kit`: 설치 키트를 이 PC에 따로 띄워 HTTPS 응답, http → https 이동, DB 포트 비공개, 교외에서 관리자 화면 403, 빈 설치 값이면 시작 거부를 확인 | 서버 대기. 실제 도메인 인증서와 바깥 접속은 서버를 받은 뒤 `deploy/server/README.md` 순서로 확인 |
| 테스트 | `make cover` | 충족 (문장 커버리지 85.8%) |

### 2.6 Phase 2 이후

**실서비스를 열기 전에 꼭 할 일**

| 항목 | 전제 조건 | 완료 기준 |
|---|---|---|
| 예약 직접 취소, 하루 예약 제한 (Phase 1에서 못 넣었다면) | Phase 1 완료 | R011, R014 해소. 경계 테스트 통과 |
| 매일 DB 백업 | Phase 1 완료 | 백업에서 복원해 서비스가 다시 뜨는 것을 1회 확인 (R004) |
| 토스 실결제 전환, 실제 학생 계정 적용 | 토스 가맹 심사, A2 | 실결제 1건 승인·환불 |
| 면허 확인 의무, 위치기반서비스사업 신고 여부 확인 | 학교 법무·개인정보 담당 (A10, A12) | 확인 결과를 arch-story.md에 반영 |
| 대역 연동 모두 끄기 | 위 항목 | 실서비스 모드로 서버가 시작됨 (대역이 켜져 있으면 시작하지 않음) |

**실서비스 이후**: 내 이용·결제 내역(F13), 셔틀 노선 등록 화면(F17, Phase 1에서 못 넣었다면), 접속 기록 조회 화면(F20 화면), 셔틀 끊김 관리자 알림(F24의 나머지), 운영 규칙 편집 화면, AWS 이전(AD-M001).

## 3. 컴포넌트 간 인터페이스

> 코딩 에이전트가 서로 다른 부분을 따로 만들어도 맞물리도록 먼저 고정하는 약속이다. 바꿔야 하면 코드보다 이 문서를 먼저 고친다.

### 3.1 폴더 구조

```text
cmd/server/              실행 시작점 (main.go). 컨테이너 상태 확인(healthcheck)도 맡는다
  app/                   설정을 읽고, 모드를 확인하고, 모듈과 어댑터를 조립한다. 테스트가 같은 조립을 쓴다
internal/
  entry/                 [진입점]
    api/                 HTTP API (학생), 만들어진 화면 파일 제공
    authmw/              인증 미들웨어 (세션, 역할, 본인 예약 확인)
    auditgate/           감사 경계 + 관리자 API. internal/admin 으로 가는 유일한 길
    inbound/             외부 수신 API (토스 리다이렉트·웹훅, 셔틀 위치, SSO 콜백)
    scheduler/           1분·30초·2초 주기 작업
    demo/                시연용 화면 (가짜 로그인, 가짜 결제창). 대역 어댑터만 참조
  rental/                [핵심 거래] 대여
  payment/               [핵심 거래] 결제
  user/                  [핵심 거래] 이용자
  shuttle/               [위치 정보] 셔틀
  query/                 [위치 정보] 조회
  admin/                 [관리] 관리
  audit/                 [공통] 감사
  rules/                 [공통] 운영 규칙
  port/
    auth/ payment/ store/ clock/ rulesource/       포트 5개
  adapter/
    sso/ toss/ postgres/ sysclock/ rulefile/       실제 어댑터
    postgres/pgtest/                               테스트마다 실제 PostgreSQL 에 새 스키마를 만들어 준다
    fake/auth/ fake/payment/ fake/clock/ fake/rulesource/   대역 어댑터 (저장소는 대역 없음)
migrations/              DB 스키마 (번호 순서)
web/
  student/  admin/       React + TypeScript. 빌드 결과(student/dist/app)를 Go 실행 파일에 넣는다 (web/embed.go)
tools/
  archcheck/             의존 규칙 검사 (make arch)
  shuttlesim/            셔틀 단말 시뮬레이터
test/
  e2e/                   Playwright. e2e(화면 시험)와 rehearsal(시연 리허설) 두 묶음
  load/                  k6 (make load)
  rehearsal/             리허설용 운영 규칙(시간 값만 줄임)과 Compose 덧붙임
  admin-ip.sh  server-kit.sh   교외 관리자 차단 시험, 서버 설치 키트 시험
deploy/
  docker-compose.yml  Caddyfile  db-init/   (Dockerfile 은 저장소 맨 위)
  docker-compose.offline.yml               바깥으로 나가는 길이 없는 망 (e2e, 리허설)
  server/                                  서버 설치 키트: README.md, .env.example, 덧붙임 Compose, check.sh, backup.sh
rules/
  rules.toml             운영 규칙 파일 (폴더째 마운트)
Makefile                 test, lint, typecheck, arch, cover, e2e, rehearsal, load, server-kit
```

대괄호는 architecture.md Module 뷰의 그룹이다. 도메인 모듈 8개는 `internal/` 바로 아래에 둔다.

### 3.2 포트 5개 (외부 연결 지점)

| 포트 | 하는 일 | 실제 | 대역 |
|---|---|---|---|
| 인증 | 로그인 주소 만들기, 로그인 결과에서 학번과 역할 받기 | 학교 SSO | 테스트 계정 선택 화면 |
| 결제 | 승인, 주문번호로 조회, 취소. 승인 결과는 승인·실패·**모름** 셋 중 하나 | 토스 | 성공·실패·응답 없음·인증만 됨 선택 |
| 저장소 | DB 읽기·쓰기, 트랜잭션 묶기 | PostgreSQL | 없음 (테스트도 실제 DB) |
| 시계 | 지금 시각 | 시스템 시계 | 앞당길 수 있는 시계 |
| 운영 규칙 | 규칙 파일 내용 읽기 | TOML 파일 | 테스트용 값 |

```go
// internal/port/auth
type Role string // "student" 또는 "admin"
type Identity struct {
    SubjectID string // 학번 또는 교직원 번호
    Name      string
    Role      Role
}
type Provider interface {
    LoginURL(state string) string
    Exchange(ctx context.Context, callback url.Values) (Identity, error)
}

// internal/port/payment
type Outcome string // "approved", "failed", "unknown"
type TossStatus string // "approved", "failed", "auth_only"(인증만 됨), "not_found", "canceled", "unknown"
type ApproveRequest struct {
    OrderID        string
    PaymentKey     string
    Amount         int64  // 장부의 금액 (원칙 13)
    IdempotencyKey string // 결제 시도 ID
}
type CancelRequest struct {
    PaymentKey     string
    Amount         int64
    Reason         string
    IdempotencyKey string
}
type Gateway interface {
    Approve(ctx context.Context, r ApproveRequest) (Outcome, error) // 시간 제한 60초는 부르는 쪽이 ctx로 건다
    Lookup(ctx context.Context, orderID string) (TossStatus, error)
    Cancel(ctx context.Context, r CancelRequest) (Outcome, error)
}

// internal/port/store
type Tx interface {
    Exec(ctx context.Context, sql string, args ...any) (rowsAffected int64, err error)
    Query(ctx context.Context, sql string, args ...any) (Rows, error)
}
type DB interface {
    Tx
    InTx(ctx context.Context, fn func(tx Tx) error) error
}
var ErrUniqueViolation = errors.New("unique violation")
// 어댑터는 고유 제약 위반을 *UniqueViolation 으로 바꿔 준다. errors.Is(err, ErrUniqueViolation) 가 참이고,
// Constraint 로 어느 제약인지 알 수 있다 (DEVICE_TAKEN 과 ALREADY_ACTIVE 구분).
type UniqueViolation struct{ Constraint string }
// 한 행 읽기 도우미. 행이 없으면 found 가 false 다.
func One(ctx context.Context, q Tx, sql string, args []any, dest ...any) (found bool, err error)

// internal/port/clock
type Clock interface{ Now() time.Time }

// internal/port/rulesource
type Source interface {
    Read(ctx context.Context) (content []byte, modified time.Time, err error)
}
```

SQL은 각 도메인 모듈 안에 둔다(예: `internal/rental/store.go`). 저장소 포트는 트랜잭션과 실행만 맡는 얇은 경계다.

### 3.3 모듈 사이 약속

| 쓰는 쪽 → 구현하는 쪽 | 약속 | 인터페이스를 정의하는 곳 |
|---|---|---|
| 결제 → 대여 | "승인해도 되나?" 확인, 결제 결과 알림 | 결제 (`payment.RentalGate`). 결제는 대여를 import하지 않는다 |
| 대여 → 결제 | 요금 청구, 환불, 미납 여부 | 결제 (`payment.Service`) |
| 대여 → 이용자 | 위치 동의와 면허 확인 여부 | 이용자 (`user.Eligibility`) |
| 대여, 감사 경계 → 감사 | 접근 기록 남기기 (반납 위치 수신, 관리자 요청) | 감사 (`audit.Recorder`) |
| 조회 → 대여 | 이용 가능한 기기 목록 | 대여 (`rental.Availability`) |
| 조회 → 셔틀 | 셔틀 최신 위치와 도착 예상 | 셔틀 (`shuttle.Positions`) |
| 모든 모듈 → 운영 규칙 | 현재 규칙 | 운영 규칙 (`rules.Current`) |
| 관리 → 대여 | 기기 등록·위치 지정·상태 변경, 강제 종료 | 대여 (`rental.Admin`) |

```go
// internal/payment — 결제가 정의하고 대여가 구현한다 (의존 규칙 3)
type RentalGate interface {
    CanApprove(ctx context.Context, chargeID string) (bool, error) // 승인 요청 직전 예약 유효 확인 (원칙 9).
    // 유효하면 대여를 "결제 대기" → "승인 확인 중"으로 옮긴다. 이미 "승인 확인 중"이면 재승인이라 true (5분 한도는 결제가 지킨다)
    OnPaid(ctx context.Context, chargeID string) error
    OnFailed(ctx context.Context, chargeID string, reason string) error
    OnPaidTooLate(ctx context.Context, chargeID string) error // 이미 풀어 준 예약이 승인됨 → 환불
}

// internal/payment — 대여가 부른다
type ChargeKind string // "prepaid", "extra"
type Service interface {
    CreateCharge(ctx context.Context, tx store.Tx, c NewCharge) (Charge, error) // 예약 트랜잭션 안에서 낼 돈 기록
    StartAttempt(ctx context.Context, chargeID string) (Checkout, error)         // 결제 시도 "준비됨" + 주문번호 발급
    RequestRefund(ctx context.Context, tx store.Tx, chargeID string, reason string) error // 기록만, 토스 호출은 트랜잭션 밖
    HasUnpaid(ctx context.Context, userID string) (bool, error)
}

// internal/payment — 관리가 부르는 구체 메서드 (④-b)
//   NeedsReview(ctx) (ReviewList, error)                   // "확인 필요" 결제 시도와 환불
//   ResolveAttempt(ctx, attemptID, approved bool) error     // 토스 관리 화면에서 확인한 결과를 반영. 승인이면 늦은 승인처럼 환불, 실패면 실패
//   ResolveRefund(ctx, refundID, done bool) error           // 토스에서 환불됨을 확인 → 완료, 아니면 다시 요청
//   Totals(ctx, dayStart) (Totals, error)                    // 대시보드: 오늘 결제·환불 금액, 미납

// internal/payment — 진입점과 스케줄러가 부르는 구체 메서드 (모듈 사이 약속이 아니다)
//   ConfirmRedirect(ctx, orderID, paymentKey, amount) (Result, error) // /payments/success. done | pending | failed
//   FailRedirect(ctx, orderID, code) error                             // /payments/fail
//   Reconcile(ctx) (int, error)                                         // 1분 대사. 대여에 못 알린 승인·실패·확인 필요도 다시 알린다
//   ProcessRefunds(ctx) (int, error)                                    // 1분마다 환불 요청을 토스에 취소 요청
//   UnpaidAmount(ctx, userID) (int64, error)                            // /api/me/rental 의 unpaid
//   PayUnpaid(ctx, userID) (Checkout, error)                            // /api/unpaid/pay. NO_UNPAID, PAYMENT_IN_PROGRESS
// RentalGate 는 선결제에만 쓴다. 추가 요금은 끝난 대여의 빚이라 대여에 묻지도 알리지도 않는다.
// OnPaid 는 여러 번 불려도 되고, 예약이 이미 풀렸으면 payment.ErrNotWaiting 을 감싸 돌려준다 → 결제가 OnPaidTooLate 로 환불을 맡긴다.

// internal/rental — 스케줄러가 1분마다 부르는 구체 메서드
//   ExpireOverdue(ctx) (int, error) // 결제 제한 시간이 지난 "결제 대기"와 예약 유지 시간이 지난 "확정"을 끝내고 환불 요청

// internal/user — 대여가 부른다
type Consents struct {
    Location bool // 위치정보 이용에 동의함 (F02)
    License  bool // 이 종류에 면허 확인이 필요 없거나 확인함 (F29). 필요한 종류는 운영 규칙 license.required_kinds
}
type Eligibility interface {
    Check(ctx context.Context, userID string, kind DeviceKind) (Consents, error) // 위치 동의, 면허 확인 여부
}

// internal/audit — 대여(반납 위치 수신)와 감사 경계(관리자 요청)가 부른다. 기록이 들어오는 곳은 이 두 곳뿐이다 (C8)
type Recorder interface {
    Record(ctx context.Context, q store.Tx, e Entry) error // 부르는 쪽 트랜잭션 안에서 추가만 한다. 실패하면 하던 일을 멈춘다
}

// internal/rental — 조회가 2초마다 부른다
type Availability interface {
    ListAvailable(ctx context.Context) ([]DeviceView, error) // 숨김이 아니고 진행 중인 대여가 없는 기기
}

// internal/shuttle — 조회가 2초마다 부른다
type Positions interface {
    Latest(ctx context.Context) ([]ShuttleView, error) // 노선, 위치, 다음 정류장, 도착 예상, 끊김 여부
}

// internal/rental — 관리가 부른다 (④-b). 기기 운영 상태와 위치는 이 약속으로만 바뀐다 (의존 규칙 4)
type Admin interface {
    Devices(ctx context.Context) ([]AdminDevice, error)                           // 모든 기기, 운영 상태, 진행 중인 대여, 처리 안 된 신고
    RegisterDevice(ctx context.Context, kind string, lat, lng float64) (DeviceView, error) // 번호를 새로 발급한다 (F15, F32)
    SetLocation(ctx context.Context, deviceID string, lat, lng float64) error   // F32
    SetStatus(ctx context.Context, deviceID, status string) error                // F16. 진행 중인 대여가 있으면 숨기지 않는다
    Overdue(ctx context.Context) ([]OverdueRental, error)                         // 예약 당시 최대 이용 시간을 넘긴 이용 (F33)
    ForceEnd(ctx context.Context, rentalID string, lat, lng float64) (ReturnResult, error) // 강제 종료, 추가 요금은 미납으로 남긴다
    Affected(ctx context.Context, from, to time.Time) ([]AffectedRental, error)  // 시간대에 진행 중이던 대여 (F20 산출)
    Counts(ctx context.Context, dayStart time.Time) (Counts, error)               // 대시보드 (F18)
}

// internal/rules — 모든 모듈이 부른다. 메모리 값을 돌려주므로 빠르다
type Current interface {
    Get() Rules // 버전 번호 포함. 예약할 때 이 값을 대여에 복사한다 (원칙 10)
}
```

### 3.4 상태와 DB 약속

**대여 상태**

| 상태 | 뜻 | 끝나는 조건 |
|---|---|---|
| `pending_payment` 결제 대기 | 기기를 선점했고 결제를 기다림 | 결제 제한 시간(3분) |
| `confirming` 승인 확인 중 | 토스에 승인을 요청했고 결과를 기다림 | 승인 요청부터 최대 5분 |
| `reserved` 확정 | 결제 완료, 학생이 기기로 가는 중 | 결제 확정부터 예약 유지 시간(5분) |
| `in_use` 이용 중 | 이용 시작 | 반납 또는 강제 종료 |
| 끝난 상태 | `returned` 반납, `expired` 만료, `payment_failed` 결제 실패, `cancelled` 취소(고장 신고 등), `force_ended` 강제 종료 | — |

**진행 중인 대여**는 앞의 네 상태(`pending_payment`, `confirming`, `reserved`, `in_use`)다. 이 상태의 대여는 기기마다 1건, 학생마다 1건만 허용한다.

```sql
CREATE UNIQUE INDEX rentals_one_active_per_device ON rentals (device_id)
  WHERE status IN ('pending_payment', 'confirming', 'reserved', 'in_use');
CREATE UNIQUE INDEX rentals_one_active_per_user ON rentals (user_id)
  WHERE status IN ('pending_payment', 'confirming', 'reserved', 'in_use');
```

**예약을 저장하는 트랜잭션** (AD-I001, 원칙 12). 예약 자격(미납, 위치 동의, 면허)은 트랜잭션 전에 검사한다.

1. 이 기기와 이 학생의 시간 지난 진행 중 대여를 끝낸다. 환불이 필요하면 환불 요청만 기록한다.
2. 기기가 숨김 상태가 아닌지 확인한다.
3. 대여(`pending_payment`, 예약 당시 규칙 복사)와 낼 돈을 넣는다.
4. 기기를 공유 잠금(`FOR SHARE`)으로 다시 읽어, 그사이 숨김이 됐으면 되돌리고 `DEVICE_UNAVAILABLE`을 알려 준다.
5. 고유 제약에 걸리면 되돌리고 `DEVICE_TAKEN` 또는 `ALREADY_ACTIVE`를 바로 알려 준다.

트랜잭션 안에서는 토스를 부르지 않는다. 환불은 트랜잭션이 끝난 뒤 결제 모듈이 처리한다.

**예약과 기기 운영 상태 변경이 겹칠 때** (원칙 1). 2026-12-10 코드 리뷰 반영 (사용자 승인).

- 관리자 상태 변경은 기기를 `FOR UPDATE`로 잠근 뒤, **다음 문장에서** 진행 중인 대여를 확인한다. 같은 문장에서 확인하면 잠금을 기다리는 동안 들어온 예약이 보이지 않는다(문장마다 그 시작 시점의 데이터를 읽는다).
- 예약의 4단계 잠금과 이 잠금이 서로를 기다리게 하므로, 숨김 변경과 예약은 함께 성공하지 않는다. 먼저 끝난 쪽이 이긴다.
- 예약은 대여를 넣은 **뒤에** 기기를 잠근다. 같은 기기의 반납과 엇갈려도 서로를 기다리다 멈추지 않는다.

**시간이 지난 예약 끝내기** (F21, AD-F003). 2026-12-10 추가.

- 결제 제한 시간이 지난 "결제 대기"와 예약 유지 시간이 지난 "확정"은 진행 중으로 보지 않는다. 목록, 내 상태, 신고는 이 대여를 없는 것으로 다룬다.
- 이런 대여는 두 곳에서 끝낸다(`expired`). 하나는 다음 예약 트랜잭션의 1단계이고, 다른 하나는 1분마다 도는 정리 작업("시간 초과 정리": `rental.ExpireOverdue` 다음 `payment.ProcessRefunds`)이다.
- 결제 전이면 낼 돈을 `void`로 바꾸고, 결제했으면 환불 요청을 기록한다. 환불 사유는 `pay_deadline`(결제 대기 만료)과 `hold_expired`(확정 후 시작 안 함)다.
- "승인 확인 중" 5분은 결제 대사가 "확인 필요"로 돌리며 처리한다.

**환불 요청** (`refunds`). 2026-12-10 추가 (사용자 승인).

| 상태 | 뜻 |
|---|---|
| `requested` 요청됨 | 장부에 기록했고 토스 취소를 기다림 |
| `done` 완료 | 토스가 취소함. 낼 돈은 `refunded`, 결제 시도는 `cancelled` |
| `needs_review` 확인 필요 | 토스가 거절했고 조회해도 취소가 아님, 또는 5분 동안 결과를 모름. 관리자 화면(④-b)에서 사람이 본다 |

- 낼 돈 1건에 환불은 1건이고 전액이다(`charge_id` 고유). 환불 요청 ID가 토스 취소의 멱등키다.
- 결과를 모르면 다음 주기에 같은 멱등키로 다시 요청한다.
- 사유는 `pay_deadline`, `hold_expired`, `paid_too_late`(풀어 준 예약이 늦게 승인됨), `device_reported`(이용 전 고장 신고), `duplicate_payment`(이미 결제된 낼 돈에 들어온 두 번째 승인)다.
- `duplicate_payment` 환불이 끝나도 낼 돈은 첫 결제로 `paid`인 채 남는다. 같은 낼 돈에 승인된 다른 시도가 남아 있으면 `refunded`로 바꾸지 않는다.

**반납과 추가 요금** (F11, F12, F31). 2026-12-10 추가 (사용자 승인).

- 반납 트랜잭션은 다음을 한 번에 한다.
  - 대여를 `returned`로 바꾼다.
  - 위치정보 수신 사실을 감사 기록에 남긴다.
  - 반납 위치를 `return_locations`(rental_id, lat, lng, source, recorded_at)에 기록한다. 보관 기간이 지나면 파기한다(F22, 잠정 6개월).
  - 기기 위치를 반납 위치로 옮긴다.
- 이용 시간(분, 버림)이 선결제 시간 + 유예를 넘으면 추가 요금 낼 돈(`extra`)을 만들고 `rentals.extra_charge_id`에 잇는다. 금액은 예약 때 복사한 규칙으로 계산한다(AD-I004). 계산은 `internal/rental/fee.go` 한 곳에만 둔다.
- 결제창은 트랜잭션이 끝난 뒤 연다. 결제하지 않으면 `open`으로 남고, 이것이 미납이다. 미납이 있으면 예약을 막고(`UNPAID`), 미납 결제(`/api/unpaid/pay`)로 푼다. 진행 중인 결제 시도가 있으면 새로 열지 않는다(`PAYMENT_IN_PROGRESS`, 원칙 8).

**고장 신고** (`device_reports`, F30). 2026-12-10 추가 (사용자 승인).

- 자기가 "확정" 또는 "이용 중"인 기기만 신고할 수 있다(`NOT_YOUR_DEVICE`). 종류는 `broken`, `missing`, `battery`다.
- 신고하면 기기 운영 상태를 `reported`로 바꿔 목록에서 숨긴다.
- "확정"이면 대여를 `cancelled`로 끝내고 선결제 환불을 요청한다(`refunded` true). "이용 중"이면 이용을 이어 가고, 반납하면 기기는 숨긴 채로 남는다.
- 관리자가 기기를 `active`로 돌리면(복귀) 남은 신고에 처리 시각(`resolved_at`)을 적는다. 관리자 기기 목록의 `reports`는 처리 시각이 없는 신고다.

**결제 결과 알림 다시 보내기** (대사 완성, AD-I002). 2026-12-10 추가 (사용자 승인). 같은 날 코드 리뷰 반영으로 실패와 "확인 필요"까지 넓힘 (사용자 승인).

- `payment_attempts.gate_notified_at`은 선결제 결과를 대여에 알린 시각이다. 승인(`OnPaid`)도, 실패와 "확인 필요"(`OnFailed`)도 알린 뒤에 적는다.
- 장부에 반영한 직후 서버가 멈추거나 알림이 실패해 이 시각이 비어 있으면, 대사가 60초 뒤 다시 알린다. 한 건이 실패해도 나머지 대사는 계속한다.
- 예약이 이미 끝나 승인을 요청하지 않은 실패(`reservation_gone`)는 대여에 알리지 않는다. 그 대여는 시간 초과 정리가 `expired`로 끝낸다.
- 추가 요금은 대여에 알릴 것이 없으므로 반영할 때 바로 적는다.

**승인 요청 순서** (원칙 8, 9, AD-I002). 2026-12-10 코드 리뷰 반영 (사용자 승인).

1. 낼 돈을 잠그고 아직 `open`인지 본다. 이미 `paid`면 이 시도를 `expired`(`charge_paid`)로 두고 "결제 완료"로 안내한다. `void`면 `expired`(`charge_void`)로 두고 실패로 안내한다. 어느 쪽도 토스를 부르지 않는다.
2. 결제 시도를 `requested`로 적는다. 같은 낼 돈에 진행 중인 시도가 있으면 고유 제약에 걸려 "확인 중"으로 안내한다.
3. 선결제면 대여에 예약이 유효한지 묻는다(`CanApprove`). 유효하면 대여가 "승인 확인 중"으로 바뀐다. 끝났으면 시도를 `failed`(`reservation_gone`)로 정리한다.
4. 토스에 승인을 요청한다.

- 장부를 먼저 적으므로 2~4 사이에서 멈춰도 대사가 "요청됨"을 찾는다. 토스가 "인증만 됨"이면 예약을 다시 확인해 같은 멱등키로 승인하거나, 예약이 끝났으면 `reservation_gone`으로 정리한다.
- 낼 돈, 결제 시도 순서로 잠근다. 승인 요청, 정산, 환불 요청이 모두 이 순서를 따라 서로를 기다리다 멈추지 않는다.
- 그래도 이미 `paid`인 낼 돈에 승인이 또 들어오면(예전 버전이 남긴 상태 등) 그 시도를 `duplicate_payment`로 환불 요청한다.

**기기 운영 상태**: `active`, `needs_check` 점검 필요, `repair` 수리 중, `charging` 충전 중, `reported` 신고됨. `active`가 아니면 학생 목록에서 숨긴다. 이 값은 대여 모듈만 바꾼다(의존 규칙 4). 예약·이용 중 여부는 기기에 따로 적지 않고 진행 중인 대여로 판단한다.

**결제 장부** (architecture.md C4)

| 대상 | 상태 |
|---|---|
| 낼 돈 (`charges`) | `open` 미결제 → `paid` 결제 완료 → `refunded` 환불됨. `open` → `void` 취소. 추가 요금의 `open`이 곧 미납이다 |
| 결제 시도 (`payment_attempts`) | `prepared` 준비됨 → `requested` 요청됨 → `approved` 승인 / `failed` 실패 / `needs_review` 확인 필요. `prepared` → `expired` 만료. `approved` → `cancelled` 취소됨(환불) |

```sql
-- 낼 돈 1건에 진행 중인 결제 시도는 하나만 (원칙 8)
CREATE UNIQUE INDEX attempts_one_inflight_per_charge ON payment_attempts (charge_id)
  WHERE status IN ('requested', 'needs_review');
```

주문번호는 결제 시도를 기록할 때 먼저 만든다. 멱등키는 결제 시도 ID(승인)와 환불 요청 ID(취소)를 쓴다.

**셔틀** (④-a): `shuttle_routes`(노선), `shuttle_stops`(노선별 순서, 이름, 위치), `shuttle_devices`(단말, 노선, 키 해시), `shuttle_positions`(단말별 최신 위치 한 줄, 보낸 시각, 받은 시각). 노선과 정류장은 개발자가 미리 넣는다. 시연 모드에서는 가상 캠퍼스의 "캠퍼스 순환" 노선(R1: 정문 → 체육관 → 중앙도서관 → 기숙사 → 공학관 → 학생회관 → 주차장 → 정문, 한 바퀴 약 1.4km, 길 위의 좌표)과 단말 하나를 넣는다.

- 도착 예상: 마지막 위치를 노선(정류장을 순서대로 이은 선)에 투영해 다음 정류장을 정하고, 남은 노선 거리를 평균 속도로 나눈다. 평균 속도는 설계 상수 분당 250m(약 시속 15km)다.
- 끊김: 마지막으로 받은 지 30초가 지나면 `stale`이다(설계 상수, 단말 전송 주기 3~10초 기준). 조회 목록을 만들 때마다(2초) 판정한다.
- 늦게 도착한 옛 위치(보낸 시각이 저장된 것보다 이른 것)는 최신 위치를 덮지 않는다. 단말 시계가 비었거나 1분 넘게 앞서면 받은 시각을 보낸 시각으로 쓴다.
- 셔틀을 읽지 못해도 조회 목록의 기기 부분은 새로 만들고, 셔틀은 이전 값을 둔다(오래되면 화면에 지연으로 보인다).

**위치정보 파기** (F22): 1분 정리 작업이 보관 기간(운영 규칙 `privacy.location_retention_days`)이 지난 `return_locations`를 지운다.

**그 밖의 테이블**: `users`(계정, 위치 동의, 면허 확인 기록), `devices`, `rule_versions`(마지막 정상 규칙과 반영 시각), `access_logs`(접근 기록), `return_locations`(반납 위치, 보관 기간이 지나면 파기), `refunds`(환불 요청), `device_reports`(고장 신고), `shuttle_devices`(단말과 키 해시), `shuttle_routes`, `shuttle_stops`, `shuttle_positions`.

### 3.5 HTTP API

**공통**

- 요청과 응답은 JSON이다. 시각은 RFC 3339(UTC), 금액은 원 단위 정수다.
- 실패하면 `{"code": "DEVICE_TAKEN", "message": "다른 학생이 먼저 예약했어요"}` 형식으로 보낸다. 화면은 `code`로 분기하고 `message`를 그대로 보여 준다.
- 로그인하면 세션 쿠키(HttpOnly, Secure, SameSite=Lax)를 준다. 서버 비밀값(`SESSION_SECRET`)으로 서명하고 DB를 읽지 않는다.
- 로그인이 필요한 요청에 세션이 없으면 401 `{"code": "UNAUTHENTICATED"}`를 보낸다. 화면은 이것을 보고 로그인 버튼을 보여 준다.
- `GET /healthz`는 상태 확인용이다(컨테이너 healthcheck). 로그인 없이 `ok`를 돌려준다.

**학생 화면 → 시스템**

| 기능 | 요청 | 보내는 값 | 받는 값 | 실패 코드 |
|---|---|---|---|---|
| 로그인 시작 | GET `/auth/login` | — | SSO 또는 가짜 로그인 화면으로 이동. 로그인하면 관리자는 `/admin/`, 학생은 `/`로 돌아온다 | — |
| 로그아웃 | POST `/auth/logout` | — | 204. 세션 쿠키를 지운다 | — |
| 주변 기기·셔틀 (폴링) | GET `/api/nearby` | — | `generatedAt`, `pollSeconds`, `rules`(prepaidMinutes, extraUnitMinutes, extraGraceMinutes: 현재 운영 규칙의 시간 값, 기기 상세 표시용), `devices`(id, number, kind, lat, lng, prepaidFee, extraFee), `shuttles`(routeId, routeName, lat, lng, nextStop, etaMinutes, stale) | — |
| 위치 동의, 면허 확인 | POST `/api/me/consents` | `location`, `license` (true) | 204 | — |
| 예약 | POST `/api/reservations` | `deviceId` | `rentalId`, `orderId`, `orderName`, `amount`, `payDeadline`, `checkout`(kind: `toss` 또는 `demo`, clientKey 또는 url) | `DEVICE_TAKEN`, `ALREADY_ACTIVE`, `DEVICE_UNAVAILABLE`, `UNPAID`, `NO_CONSENT`, `LICENSE_REQUIRED` |
| 내 예약·이용 상태 | GET `/api/me/rental` | — | `rental`(null 또는 id, status, deviceId, deviceNumber, kind, payDeadline, holdUntil, startedAt, elapsedMinutes, expectedExtra), `unpaid`(null 또는 amount) | — |
| 이용 시작 | POST `/api/rentals/start` | `code` (QR 내용 또는 기기 번호) | `startedAt` | `NO_RESERVATION`, `WRONG_DEVICE`, `HOLD_EXPIRED` |
| 반납 | POST `/api/rentals/return` | `lat`, `lng`, `source`(`gps` 또는 `map`) | `minutes`, `extraAmount`, 추가 요금이 있으면 `orderId`와 `checkout` | `NOT_IN_USE` |
| 고장 신고 | POST `/api/reports` | `deviceId`, `kind`(`broken`, `missing`, `battery`), `memo` | `refunded` (이용 전이면 true) | `NOT_YOUR_DEVICE` |
| 미납 결제 시작 | POST `/api/unpaid/pay` | — | `orderId`, `amount`, `checkout` | `NO_UNPAID`, `PAYMENT_IN_PROGRESS` |

2026-12-10 추가 (사용자 승인): `/api/nearby`의 `rules`, `/api/me/rental`의 `rental.deviceId`. 기존 필드는 그대로다.

2026-12-10 추가 (사용자 승인): 로그아웃(`POST /auth/logout`), 로그인 뒤 관리자는 `/admin/`으로 이동, 확인 필요 환불 처리(`POST /api/admin/refunds/{refundId}/resolve`).

폴링 간격은 서버가 `pollSeconds`로 알려 준다. 기본 5초이고 7초까지 바꿀 수 있다. 화면은 보이는 동안에만 폴링한다.

**외부 → 시스템**

| 기능 | 요청 | 받는 값 | 처리 |
|---|---|---|---|
| 토스 결제 성공 리다이렉트 | GET `/payments/success` | paymentKey, orderId, amount | `amount`가 장부와 다르면 승인하지 않고 실패로 기록한다. 같으면 장부 금액으로 승인을 요청한다. 5초 안에 끝나면 결과 화면으로, 아니면 "결제 확인 중" 화면으로 보내고 뒤에서 60초까지 기다린다 |
| 토스 결제 실패 리다이렉트 | GET `/payments/fail` | code, message, orderId | 결제 시도를 실패로 기록하고 예약 화면으로 보낸다 |
| 토스 웹훅 | POST `/webhooks/toss` | 토스 형식 | 내용은 믿지 않는다. 주문번호(`data.orderId`, 없으면 `orderId`)만 꺼내, 그 주문을 즉시 토스에 조회해 확정된 결과(승인, 실패, 취소)만 반영하고, 확정되지 않았으면 대사에 맡긴다. 항상 200으로 바로 답하고 조회는 뒤에서 한다 |
| 셔틀 위치 | POST `/ingest/shuttles` | 헤더 `Authorization: Bearer {단말 키}`, 본문 `lat`, `lng`, `sentAt` | 204. 키가 틀리면 401 (3.6) |
| SSO 로그인 콜백 | GET `/auth/callback` | 프로토콜에 따름 (A2) | 세션 쿠키 발급. 첫 로그인이면 계정 생성 |

**관리자 화면 → 시스템** (`/api/admin/` 아래. 교내 IP에서만 열리고 모든 요청이 감사 경계를 지난다)

감사 경계는 요청을 처리하기 전에 기록부터 남긴다. 로그인하지 않았거나 관리자가 아닌 요청도 거부하기 전에 기록한다. 로그인하지 않았으면 401 `UNAUTHENTICATED`, 관리자가 아니면 403 `FORBIDDEN`이다. 기록을 남기지 못하면 503 `AUDIT_UNAVAILABLE`로 거부한다(기록 누락 0건). 관리자 여부는 쿠키가 아니라 요청마다 DB의 계정 역할로 확인한다(권한을 빼면 바로 막힌다).

| 기능 | 요청 | 피처 |
|---|---|---|
| 대시보드 | GET `/api/admin/dashboard` | F18 |
| 기기 목록, 등록 | GET, POST `/api/admin/devices` (등록하면 기기 번호와 QR 주소를 돌려줌) | F15 |
| 위치 지정 | PUT `/api/admin/devices/{id}/location` | F32 |
| 상태 변경 | PUT `/api/admin/devices/{id}/status` | F16 |
| 시간 넘긴 이용, 강제 종료 | GET `/api/admin/rentals/overdue`, POST `/api/admin/rentals/{id}/force-end` | F33 |
| 확인 필요 결제 | GET `/api/admin/payments/needs-review`, POST `/api/admin/payments/{attemptId}/resolve` | F19 |
| 현재 규칙 | GET `/api/admin/rules` (현재 값, 마지막 반영 시각, 파일 오류) | F35 |
| 확인 필요 환불 처리 | POST `/api/admin/refunds/{refundId}/resolve` | F19 |
| 영향받은 학생 산출 | GET `/api/admin/incidents/affected?from=&to=` (화면은 Phase 2) | F20 |

관리자 화면은 `/admin/`에서 열린다(학생 화면과 다른 앱). 관리자 API의 주고받는 값 (④-b, 2026-12-10):

| 요청 | 보내는 값 | 받는 값 | 실패 코드 |
|---|---|---|---|
| GET `dashboard` | — | `generatedAt`, `devices`(total, available, reserved, inUse, hidden), `today`(rentals, paidAmount, refundedAmount), `unpaid`(count, amount), `needsReview`(attempts, refunds), `overdue` | — |
| GET `devices` | — | `devices`: id, number, kind, opsStatus, lat, lng, `rental`(null 또는 id, status, userName, startedAt), `reports`(kind, memo, createdAt: 아직 복귀 안 한 신고) | — |
| POST `devices` | `kind`, `lat`, `lng` | 201. id, number, kind, `qrUrl` | `BAD_REQUEST` |
| PUT `devices/{id}/location` | `lat`, `lng` | 204 | `DEVICE_NOT_FOUND`, `BAD_REQUEST` |
| PUT `devices/{id}/status` | `status`(active, needs_check, repair, charging) | 204. `active`로 바꾸면 신고된 기기의 복귀다 | `DEVICE_NOT_FOUND`, `DEVICE_BUSY`(진행 중인 대여가 있어 숨길 수 없음), `BAD_REQUEST` |
| GET `rentals/overdue` | — | `rentals`: id, deviceId, deviceNumber, kind, userName, subjectId, startedAt, minutes, maxMinutes, expectedExtra | — |
| POST `rentals/{id}/force-end` | `lat`, `lng`(기기를 둔 곳) | `minutes`, `extraAmount`(미납으로 남음) | `NOT_IN_USE` |
| GET `payments/needs-review` | — | `attempts`: id, orderId, kind, amount, userName, requestedAt. `refunds`: id, orderId, amount, reason, lastError, createdAt, userName | — |
| POST `payments/{attemptId}/resolve` | `result`(approved, failed) | 204 | `NOT_NEEDS_REVIEW` |
| POST `refunds/{refundId}/resolve` | `result`(done: 토스에서 환불됨을 확인, retry: 다시 요청) | 204 | `NOT_NEEDS_REVIEW` |
| GET `rules` | — | `version`, `appliedAt`, `lastError`, `lastErrorAt`, `time`, `license`, `fees`, `privacy` | — |
| GET `incidents/affected?from=&to=` | RFC 3339 시각 | `students`: userId, subjectId, name, `rentals`(id, deviceNumber, status, createdAt, endedAt) | `BAD_REQUEST` |

경로는 모두 `/api/admin/` 아래다. "오늘"은 한국 시간 0시부터다.

**시연용 화면** (개발·시연 모드에서만 열림): `/demo/login`(테스트 계정 선택 + 시연 비밀번호), `/demo/pay`(성공·실패·응답 없음·인증만 됨 선택 후 `/payments/success` 또는 `/payments/fail`로 이동).

- 가짜 결제를 쓰면 예약 응답의 `checkout`은 `{"kind": "demo", "url": "/demo/pay?orderId=…&amount=…&orderName=…"}`이다. 시연용 화면은 결제 모듈을 참조하지 않으므로 필요한 값을 주소로 받는다(의존 규칙 8). 서버는 돌아온 금액을 믿지 않고 장부와 비교한다.
- 결제창에서 돌아오면 서버는 결과에 따라 `/?payment=done`, `/?payment=pending`(확인 중), `/?payment=failed`로 보낸다.

### 3.6 셔틀 단말 인증

Stage 4에서 Stage 5로 넘긴 결정이다.

- 단말마다 키를 하나 발급한다. 개발자가 단말을 등록할 때 키를 만들고, 서버에는 해시만 저장한다.
- 단말은 HTTPS로 보내고, 키를 `Authorization` 헤더에 담는다. 등록되지 않았거나 키가 틀리면 401로 거부하고 기록한다.
- 시뮬레이터도 같은 방식으로 자기 키를 쓴다. 그래서 실제 단말로 바꿔도 서버 코드는 바뀌지 않는다.
- 키는 무작위 32바이트(16진수 64자)이고, 서버는 SHA-256 해시만 저장한다. 단말 등록은 `go run ./cmd/shuttlectl register --route R1 --name 1호차`로 하고, 키는 이때 한 번만 보여 준다.
- 시연 모드에서는 `DEMO_SHUTTLE_KEY`(Compose 기본값 있음)로 시연용 단말을 넣고, 시뮬레이터(`cmd/shuttle-sim`, Compose의 `shuttle-sim` 서비스)가 같은 키로 3초마다 위치를 보낸다. `docker compose stop shuttle-sim`으로 끊김을 시연한다. 시뮬레이터는 같은 Compose 네트워크 안에서 앱에 바로 보낸다(실제 단말은 HTTPS로 Caddy에 보낸다). 실서비스 모드에서 `DEMO_SHUTTLE_KEY`가 있으면 서버가 시작하지 않는다.
- A4를 확인해 보니 단말 업체 서버가 대신 보내는 구조라면, 업체 서버에 키 하나를 주는 것으로 이 절만 바꾼다. 업체 서버에서 우리가 가져와야 하는 구조라면 A4가 깨진 것이므로 설계 변경 절차(Evolution)를 밟는다.

### 3.7 QR 코드와 기기 번호

- QR에는 `https://{도메인}/d/{기기 번호}` 주소를 넣는다. 휴대폰 기본 카메라로 찍어도 우리 화면이 열리고, 화면 안의 QR 인식으로 찍어도 같은 번호를 얻는다(AD-U001).
- 기기 번호는 종류 글자와 숫자 4자리다. 예: `K0123`(전동킥보드), `B0045`(전기자전거). 카메라를 쓸 수 없으면 이 번호를 입력한다.
- 학생 화면의 "이용 시작"은 스캔 창을 연다. 카메라로 QR을 읽으면 그 내용을 바로 `/api/rentals/start`의 `code`로 보낸다. 카메라를 쓸 수 없으면(권한 거부, 카메라 없음, HTTPS가 아님) 같은 창에서 번호를 입력한다. 예약한 기기인지는 서버가 확인하고, 다른 기기면 창에 `WRONG_DEVICE` 안내를 띄운 채 계속 찍는다.
- 휴대폰 기본 카메라로 찍어 `/d/{기기 번호}`로 들어오면, 확정된 예약이 있을 때는 "이 기기로 이용 시작" 카드를 보여 준다(찍기 → 주소 열기 → 시작, 3단계). 예약이 없으면 그 기기를 골라 상세를 연다. 로그인 전이면 로그인을 마친 뒤 이어서 한다(브라우저 세션 저장소에 10분 동안 둔다).
- 관리자 화면은 기기를 등록하면 바로, 기기 목록에서는 "QR" 버튼으로 인쇄용 QR을 보여 준다.

> 2026-12-10 결정 (사용자): QR 인증은 기기 실물(QR 스티커)이 있어야 하므로 시연에서는 모의 인증으로 한다. 스캔 창에 "{기기 번호} QR 모의 인증" 버튼을 둔다.
> - 버튼은 예약한 기기의 QR에 담길 주소(`https://{도메인}/d/{기기 번호}`, 관리자 화면이 인쇄하는 것과 같다)를 카메라로 읽은 값과 같은 길로 `/api/rentals/start`의 `code`로 보낸다. 예약한 기기인지는 서버가 그대로 확인한다. 서버와 HTTP API는 바뀌지 않는다.
> - 화면에 보이는 기기 번호를 입력하는 것과 확인 수준이 같아서 새로 열리는 길은 없다.
> - 카메라 인식과 번호 입력은 그대로 둔다. 인쇄한 QR이 있으면 카메라로도 시연할 수 있다.
> - 가상 캠퍼스 지도처럼 시연 단계의 기능이다. 실서비스 모드(`APP_MODE=prod`)로 바꿀 때 시연 모드에서만 보이게 한다. 지금 화면은 서버의 모드를 모르므로, 그때 모드를 알려 줄 HTTP API를 먼저 문서에 정하고 사용자 확인을 받는다.

### 3.8 운영 규칙 파일 (TOML)

```toml
# 운영 규칙 파일. 운영 담당자가 고친다. 저장하면 1분 안에 반영된다.
# 한 항목이라도 허용 범위를 벗어나면 파일 전체를 적용하지 않고 기존 값을 유지한다.

[time]
prepaid_minutes = 30          # 선결제로 탈 수 있는 시간, 1~120
extra_unit_minutes = 10       # 추가 요금 단위, 1~60
extra_grace_minutes = 5       # 추가 요금 유예, 0~30 (0이면 유예 없음)
payment_timeout_minutes = 3   # 결제 제한 시간, 1~10
hold_minutes = 5              # 예약 유지 시간(결제 확정부터), 1~30
max_use_minutes = 120         # 최대 이용 시간, prepaid_minutes보다 크고 480 이하

[license]
required_kinds = ["kickboard"]  # 면허 확인이 필요한 기기 종류

[fees.kickboard]
prepaid_fee = 1500   # 선결제 요금, 100~5000원 (임시값: 운영 담당자 확인 전, A9)
extra_fee = 500      # 추가 요금 단위당, 100~2000원 (임시값)

[fees.ebike]
prepaid_fee = 1000   # 임시값
extra_fee = 300      # 임시값

[privacy]
location_retention_days = 180  # 반납 위치 보관 기간, 1~1825일 (잠정 6개월, A10과 함께 확인)
```

2026-12-10 추가 (사용자 승인): `[privacy]`. 보관 기간도 시간 값이므로 코드에 적지 않고 이 파일에서 읽는다.

- 서버는 30초마다 파일을 다시 읽는다. 통과하면 DB(`rule_versions`)에 저장한 다음 적용한다(원칙 11).
- 파일은 `rules/` 폴더째 컨테이너에 마운트한다. 편집기가 파일을 새로 만들어 바꿔치기해도 변경을 놓치지 않기 위해서다.

### 3.9 실행 모드와 설정

| 설정 (환경 변수) | 값 | 설명 |
|---|---|---|
| `APP_MODE` | `dev`, `demo`, `prod` | `prod`에서 대역이 하나라도 켜져 있으면 서버가 시작하지 않는다(원칙 16) |
| `AUTH_ADAPTER` | `fake`, `sso` | 인증 포트의 어댑터 |
| `PAYMENT_ADAPTER` | `fake`, `toss` | 결제 포트의 어댑터 |
| `DEMO_PASSWORD` | 문자열 | 가짜 로그인 비밀번호. `dev`, `demo`에서 필수 |
| `DATABASE_URL` | 접속 문자열 | PostgreSQL 18 |
| `RULES_DIR` | 예: `/rules` | 운영 규칙 폴더 |
| `TOSS_CLIENT_KEY`, `TOSS_SECRET_KEY` | 키 | 주문번호로 조회할 수 있는 종류의 키(A3). 토스 개발자센터의 "API 개별 연동 키"(`test_ck_`·`test_sk_`, 실결제는 `live_`). 결제위젯 키(`gck`·`gsk`)는 조회가 거부된다 |
| `PUBLIC_BASE_URL` | 예: `https://도메인` | 결제 리다이렉트 주소와 QR 주소 |
| `POLL_SECONDS` | 5 (최대 7) | 화면 폴링 간격 |
| `SESSION_SECRET` | 32바이트 이상 | 세션 쿠키 서명. `prod`에서 필수. `dev`, `demo`에서 비우면 시작할 때마다 임시 값을 만든다(재시작하면 다시 로그인) |
| `HTTP_ADDR` | 기본 `:8080` | 앱 컨테이너가 듣는 주소. 바깥은 Caddy가 받는다 |

Docker Compose에만 쓰는 값: `HTTPS_PORT`(기본 443), `DB_PORT`(기본 5432), `SITE_ADDRESS`(Caddy 사이트 주소, 기본 `localhost`). `make e2e`는 포트를 8443, 5433으로, `make rehearsal`은 9443, 5434로 바꿔 시연용 스택과 따로 빈 DB로 돌리고 끝나면 지운다.

서버 설치 키트(`deploy/server`)는 `deploy/server/.env`에서 값을 읽는다. 위의 값에 더해 `SITE_ADDRESS`에 학교에서 받은 도메인을 넣으면 Caddy가 인증서를 자동으로 받는다(80 포트가 열려 있어야 한다, `HTTP_PORT` 기본 80). `DB_PASSWORD`, `DEMO_PASSWORD`, `SESSION_SECRET`, `DEMO_SHUTTLE_KEY`, `ADMIN_ALLOWED_CIDRS`는 비어 있으면 시작하지 않는다. 키트는 지금 `APP_MODE=demo`로 올린다. 실제 SSO 어댑터가 생기면 `prod`로 바꾼다.

시연 계정은 학생 A~D와 관리자다. C와 D는 QR 시험과 리허설이 다른 시나리오와 섞이지 않게 따로 쓴다.

교내 IP 대역은 `ADMIN_ALLOWED_CIDRS`(공백으로 구분, 개발·시연 기본값은 사설망과 루프백)로 Caddy에 넘기고, Caddy가 그 밖에서 온 `/admin`과 `/api/admin/` 요청을 403으로 막는다. `DEMO_SHUTTLE_KEY`는 시연용 셔틀 단말 키다(3.6). 시계 대역은 테스트에서만 쓰고 실행 설정에는 없다.

## 4. 테스트 작성 원칙

- 테스트 기준은 `docs/`의 ACAD 산출물, 특히 `architecture.md`, `validation-report.md`, `implementation-plan.md`의 완료 기준과 ADR을 우선한다.
- 기능 구현과 함께 최소 단위 테스트를 작성한다.
- 테스트를 나중에 작성하는 경우, 해당 구현은 완료가 아니라 `테스트 보완 필요` 상태로 남긴다.
- 유닛 테스트는 코드의 내부 함수만이 아니라 Stage 5 완료 기준을 검증할 수 있어야 한다.
- 통합 테스트는 Walking Skeleton 경로를 검증하는 것을 **최소 1개 항상 포함**한다. 이 프로젝트에서는 1절 시나리오를 Playwright로 끝까지 돌리는 테스트다.
- 품질 속성(성능·가용성 등)의 런타임 검증은 ACAD 범위 밖이다. 인수 시험·스트레스 시험의 영역이다. ASR 검증은 Stage 4에서 설계 수준으로 마쳤다. 다만 이 프로젝트는 2천 명 부하 테스트(k6)를 Phase 1 완료 기준에 넣기로 했다.
- 구조 기준: ACAD 기본값은 **분기 커버리지 80%**다. Go 기본 도구는 분기 커버리지를 재지 못하므로 **문장 커버리지 80%**로 대신한다. 대상은 `internal/` 전체이고, 실제 외부 어댑터(`adapter/sso`, `adapter/toss`)는 빼고 토스 테스트 모드에 붙이는 별도 테스트로 확인한다. 명령: `make cover`. `cmd/server/app`의 HTTP 경로 테스트도 `internal/`을 지나므로 함께 돌리고, 테스트 파일이 있는 패키지만 실행한다(자동으로 받은 Go 툴체인에 `covdata` 도구가 없어 테스트 없는 패키지를 `-cover`로 돌리면 실패한다). 대상은 그대로 `-coverpkg=./internal/...`다
  - 커버리지는 필요조건이지 기준이 아니다. 기준은 위의 완료 기준과 ADR 검증이다. 숫자를 채우려고 단언(assertion) 없는 테스트를 쓰지 않는다.
- `run_checks`는 테스트 작성 여부를 판단하지 않고, 있는 테스트·린트·타입체크를 실행한다.
- 의존 규칙 검사(`make arch`)는 `run_checks`가 함께 실행한다. **arch 실패는 완료를 막지 않는다.** 위반을 보고하고, 처리는 사용자가 정한다.

**무엇을 어떤 테스트로 증명하는가**

| 증명할 것 | 테스트 | 출처 |
|---|---|---|
| 이중 예약 0건 | 같은 기기에 고루틴 100개로 동시 예약 → 성공 1. 한 학생이 여러 기기에 동시 예약 → 성공 1. 실제 PostgreSQL | AD-I001 |
| 결제 일치 | 결제 대역에 응답 없음·실패·지연·인증만 됨을 주입하고, 시계 대역으로 60초와 5분을 넘긴다 → 5분 안에 해소, 같은 낼 돈에 승인 2건 0 | AD-I002 |
| 시간 초과 처리 | 시계 대역으로 3분·5분·2시간을 넘긴다 → 다음 1분 주기 안에 처리 | AD-I003 |
| 요금 | 시작값 기준 표 테스트. 30분 0회, 35분 0회, 36분 1회, 40분 1회, 41분 2회, 50분 2회, 2시간 9회, 3시간 9회(상한) | AD-I004 |
| 운영 규칙 | 범위 밖 값 → 파일 전체 거부. 파일 없음 → 거부. 재시작 → DB의 마지막 정상 규칙. 진행 중인 대여 → 예약 당시 값 | AD-M003 |
| 외부 없이 실행 | 대역 모드, 바깥으로 나가는 길이 없는 망에서 S1~S6, S10~S12를 Playwright로 완주 (`make rehearsal`) | AD-T001 |
| 시작 차단 | `prod` 모드에 대역 설정 → 서버 시작 실패 | 원칙 16 |
| 접근 기록 | 관리자 API를 모두 부르는 테스트 → 요청 수와 기록 수가 같다 | AD-S003 |
| 조회 속도 | k6로 2천 명 동시 폴링 → 95%가 1초 이내 (`make load`, 시연용 스택에 보낸다) | AD-P001 |
| 셔틀 반영 | 시뮬레이터 전송 → 10초 안에 `/api/nearby`에 반영. 멈추면 `stale` | AD-P002, F24 |

## 5. 아키텍처 준수 검사 (`make arch`)

architecture.md 5절 "의존 규칙"을 코드의 실제 import 관계와 대조한다. R015(코딩 에이전트가 설계 규칙을 어긴 코드를 만듦)를 막는 장치다.

- **도구**: 직접 만든 검사 `tools/archcheck`. Go 기본 명령 `go list -json ./...`의 import 목록(테스트 파일 제외)을 읽어 규칙과 비교한다. 외부 도구는 쓰지 않는다.
- **규칙은 architecture.md의 직역이다.** 규칙마다 출처를 주석으로 남긴다. 새 규칙이 필요하면 architecture.md에 먼저 적는다.
- **허용 목록** (2026-12-10): `github.com/BurntSushi/toml`을 `internal/rules`에만 허용한다. 운영 규칙 포트는 파일 내용(바이트)만 돌려주므로 형식 해석은 운영 규칙 모듈이 맡는다. 외부 시스템이 아니라 형식 해석 라이브러리라 원칙 6(외부 연동은 포트 뒤에)의 대상이 아니다.
- `cmd/server`는 모든 것을 조립하는 곳이라 검사에서 뺀다.

| # | architecture.md 규칙 | 검사 방법 |
|---|---|---|
| 1 | 도메인 모듈은 포트에만 의존한다 | 도메인 모듈 8개가 `internal/adapter/...`나 외부 모듈(표준 라이브러리와 허용 목록 제외)을 import하면 위반. 허용 목록은 규칙 파일에 적고 처음엔 비워 둔다 |
| 2 | 어댑터는 도메인 모듈을 참조하지 않는다 | `internal/adapter/...`가 도메인 모듈을 import하면 위반 |
| 3 | 순환 없음, 결제 → 대여는 인터페이스로만 | 순환은 Go 컴파일러가 막는다. `internal/payment`가 `internal/rental`을 import하면 위반 |
| 4 | 기기 상태 변경은 대여 모듈만 | `devices` 테이블을 바꾸는 SQL(`UPDATE devices`, `INSERT INTO devices`, `DELETE FROM devices`)이 `internal/rental` 밖에 있으면 위반 (문자열 검사) |
| 5 | 관리 모듈은 감사 경계로만 | `internal/admin`을 import하는 패키지가 `internal/entry/auditgate` 밖에 있으면 위반 |
| 6 | 그룹 방향: 관리 → 위치 정보 → 핵심 거래 | 핵심 거래(rental, payment, user)가 위치 정보(shuttle, query)나 관리(admin)를 import하면 위반. 위치 정보가 관리를 import하면 위반. 공통(audit, rules)이 다른 도메인 그룹을 import하면 위반. 셔틀이 조회를 import하면 위반(원칙 15) |
| 7 | 운영 규칙 포트는 운영 규칙 모듈만 | `internal/port/rulesource`를 import하는 패키지가 `internal/rules`와 그 어댑터 밖에 있으면 위반. "요금 계산은 대여만"은 import로 확인할 수 없어 리뷰와 요금 테스트로 확인한다 |
| 8 | 시연용 화면은 대역 어댑터만 | `internal/entry/demo`가 실제 어댑터를 import하면 위반. 도메인 모듈이 `internal/entry/demo`를 import하면 위반 |
| 원칙 4 | 조회는 DB·외부를 직접 부르지 않는다 | `internal/query`가 `internal/port/store`, `port/payment`, `port/auth`를 import하면 위반 |

**카나리아 확인 (필수)**: 검사를 만든 직후, 실제로 있는 의존을 일부러 금지하는 규칙을 잠깐 넣는다. 예: "`internal/rental`은 `internal/port/clock`을 import하면 안 된다". `make arch`가 실패하는 것을 확인한 다음 그 규칙을 지운다. 이 확인을 거친 뒤에만 "위반 0"을 믿는다.

**실행**: `make arch`. 이 이름이면 `run_checks`가 함께 돌린다. 결과는 보고만 하고 완료를 막지 않는다. 설계가 바뀌면(Evolution L3 이상) 규칙도 같이 고치고 카나리아를 다시 돌린다.

## 6. 리스크와 이 계획의 연결

| 리스크 | 이 계획에서 막는 곳 |
|---|---|
| R001 한 달 안에 다 못 만듦 | 2.3 매주 점검과 끝까지 지킬 것. 미뤄 둔 기능은 여유가 있을 때만 (2.4) |
| R002 막판에 실제 연동이 안 됨 | ② 기반(1주차)에서 토스 테스트 모드 연결 |
| R004 서버 1대 고장 | ⑤에서 컨테이너 자동 재시작과 손 백업 스크립트(`deploy/server/backup.sh`). 매일 자동 백업은 Phase 2 |
| R005 관리자 계정 도용 | ④-b에서 Caddy 교내 IP 제한 |
| R006 가짜 로그인으로 외부인 접속 | ②에서 시연 비밀번호와 실서비스 모드 시작 차단 |
| R008 회선 부족 | ⑤ 부하 테스트, 폴링 간격 설정(`POLL_SECONDS`) |
| R011, R014 취소 버튼·하루 제한 없음 | 2.4 시간이 남으면 1, 2번. 못 넣으면 실서비스 전 필수 |
| R013 시간 지난 예약이 남음 | ③ 만료 자동 테스트 |
| R015 에이전트가 설계 규칙을 어김 | 5절 의존 규칙 검사, 4절 P0 자동 테스트, 에이전트 지침 파일(CLAUDE.md, AGENTS.md, GEMINI.md) |

## 7. 코딩 에이전트 작업 방식

- 2.2의 순서대로 한 단계씩 만든다. 단계는 그 단계의 완료 기준을 테스트로 증명했을 때 끝난다.
- 완료라고 말하기 전에 `make test lint typecheck arch`를 돌리고 결과를 함께 보고한다.
- 3절의 약속(포트, 모듈 사이 인터페이스, 상태, HTTP API)을 바꿔야 하면 코드를 고치기 전에 사람에게 묻고 이 문서부터 고친다. architecture.md의 결정까지 바뀌면 설계 변경 절차(Evolution)를 밟는다.
- 요금·시간 값을 코드에 적지 않는다. 테스트도 운영 규칙 대역에 값을 넣어 쓴다.
