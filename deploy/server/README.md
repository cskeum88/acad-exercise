# 서버 설치 키트

전산실 서버(안 되면 AWS) 한 대에 시연 환경을 올리는 방법이다. 개발자 PC의 `make up`과 같은 컨테이너 4개(caddy, app, db, shuttle-sim)를 쓰고, 이 폴더의 덧붙임 설정으로 실제 도메인과 비밀 값만 바꾼다.

## 지금 무엇이 올라가나

| 항목 | 지금 | 바꾸는 때 |
|---|---|---|
| 로그인 | 시연용 가짜 로그인(학생 A~D, 관리자) + 시연 비밀번호 | 학교 SSO 연동 승인(A2) 뒤 SSO 어댑터를 만들고 `APP_MODE=prod` |
| 결제 | 가짜 결제창. 토스 테스트 키가 있으면 토스 테스트 결제(A3) | 가맹 심사 뒤 실결제 키 |
| 지도 | 가상 캠퍼스 그림 | 네이버 지도 키를 받은 뒤 |
| 셔틀 | 시뮬레이터 | 셔틀 단말 전송 방식 확인(A4) 뒤 `shuttlectl`로 단말 등록 |

`APP_MODE=demo`로 돈다. 실서비스 모드(`prod`)에서는 대역이 하나라도 켜져 있으면 서버가 시작하지 않는다.

## 서버 조건 (A1, A6)

- Linux VM 1대, 4코어·8GB 메모리 이상, 디스크 20GB 이상
- 공인 IP와 학교에서 받은 도메인. 도메인의 DNS가 이 서버를 가리킨다
- 바깥에서 80, 443 포트로 들어올 수 있다. 80은 인증서 발급(Let's Encrypt)과 https 이동에 쓴다
- 관리자 화면을 열 교내 IP 대역을 안다. 서버가 접속자의 실제 IP를 볼 수 있어야 한다(앞에 다른 프록시가 있으면 전산실과 확인)
- Docker Engine과 Docker Compose 플러그인(v2.24 이상). 설치는 Docker 공식 문서의 배포판별 안내를 따른다
- 학생은 LTE로 접속하고 토스는 결제 결과를 이 도메인으로 보낸다(토스 테스트 결제를 쓸 때)

## 설치 순서

저장소 맨 위 폴더에서 한다.

```sh
# 1. 받기
git clone <저장소 주소> campus-mobility && cd campus-mobility

# 2. 설치 값 채우기. 비밀 값은 서버에서 만든다
cp deploy/server/.env.example deploy/server/.env
openssl rand -hex 32   # SESSION_SECRET, DEMO_SHUTTLE_KEY 에 각각 새로 만들어 넣는다
openssl rand -hex 16   # DB_PASSWORD
vi deploy/server/.env

# 3. 점검: 빠진 값, DNS, 포트, Compose·Caddy 설정
sh deploy/server/check.sh

# 4. 올리기 (처음에는 이미지를 만드느라 몇 분 걸린다)
alias dc='docker compose -f deploy/docker-compose.yml -f deploy/server/docker-compose.server.yml --env-file deploy/server/.env'
dc up -d --build --wait
```

`deploy/server/.env`와 `deploy/server/backups/`는 저장소에 올라가지 않는다(`.gitignore`).

## 설치 뒤 확인

1. 휴대폰 LTE로 `https://도메인`을 연다. 자물쇠가 보이고(정식 인증서) 로그인 버튼이 나온다.
2. 시연 비밀번호로 학생 A로 로그인해 지도와 기기 목록, 셔틀이 보이는지 본다 (S1, S2).
3. 교내망 PC에서 `https://도메인/admin/`이 열리고, LTE 휴대폰에서는 "교내 네트워크에서만" 안내가 나온다 (R005).
4. 관리자 화면의 기기 목록에서 "QR"을 눌러 시연할 기기의 QR을 인쇄해 붙인다. 학생 휴대폰 기본 카메라로 찍으면 학생 화면이 열린다.
5. 시연 순서는 `docs/demo-script.md`를 따른다.

이 PC에서 키트를 미리 시험하려면 `make server-kit`(포트 10080, 10443으로 띄워 확인하고 지운다).

## 운영

| 할 일 | 명령 |
|---|---|
| 상태 | `dc ps` |
| 로그 | `dc logs -f app` (Caddy 인증서 문제는 `dc logs caddy`) |
| 다시 시작 | `dc restart app` |
| 새 버전 올리기 | `git pull && dc up -d --build --wait` |
| 내리기 (데이터 유지) | `dc down` |
| 운영 규칙 바꾸기 | `rules/rules.toml`을 고친다. 1분 안에 반영되고, 범위 밖 값이 있으면 파일 전체를 쓰지 않고 이전 규칙을 유지한다. 관리자 화면 "운영 규칙"에서 확인 |
| 폴링 간격 늘리기 (회선 부족, R008) | `.env`의 `POLL_SECONDS`(최대 7)를 고치고 `dc up -d` |

컨테이너는 모두 `restart: unless-stopped`라 서버가 재부팅되거나 프로세스가 죽으면 다시 뜬다(R004). Docker 서비스가 부팅 때 켜지도록 `sudo systemctl enable docker`를 해 둔다.

## 백업과 되살리기

매일 자동 백업은 Phase 2다(R004). 시연 전후와 새 버전을 올리기 전에 손으로 한다.

```sh
sh deploy/server/backup.sh                      # deploy/server/backups/campus-날짜.sql.gz
gunzip -c deploy/server/backups/campus-날짜.sql.gz | dc exec -T db psql -U campus -d campus   # 되살리기
```

## AWS로 갈 때

전산실 서버를 쓸 수 없으면(0절 1번) EC2 한 대에 같은 순서로 올린다. 보안 그룹에서 80, 443만 열고, 고정 IP(Elastic IP)를 붙여 도메인이 그 IP를 가리키게 한다. 관리자 화면 제한(`ADMIN_ALLOWED_CIDRS`)에는 학교의 공인 IP 대역을 넣는다.
