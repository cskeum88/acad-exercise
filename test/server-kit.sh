#!/bin/sh
# 서버 설치 키트(deploy/server) 시험. 이 PC 에서 키트 그대로 따로 띄워(포트 10080, 10443) 확인하고 지운다.
# - 빈 .env.example 로는 시작하지 않는다(필수 값 확인).
# - 시작하면 HTTPS 로 답하고, http 는 https 로 보내고, DB 포트는 바깥에 열리지 않는다.
# - 교내 대역(문서용 예시 203.0.113.0/24) 밖인 이 PC 에서는 관리자 화면이 403 이다.
# 실제 도메인 인증서 발급은 서버에서만 확인할 수 있다 (README 의 "설치 뒤 확인").
set -u
cd "$(dirname "$0")/.."
ENV=$(mktemp)
P=campusmobility-serverkit
cat > "$ENV" <<VARS
SITE_ADDRESS=localhost
ADMIN_ALLOWED_CIDRS=203.0.113.0/24
DEMO_PASSWORD=$(openssl rand -hex 8)
SESSION_SECRET=$(openssl rand -hex 32)
DB_PASSWORD=$(openssl rand -hex 16)
DEMO_SHUTTLE_KEY=$(openssl rand -hex 32)
HTTP_PORT=10080
HTTPS_PORT=10443
VARS
COMPOSE="docker compose -p $P -f deploy/docker-compose.yml -f deploy/server/docker-compose.server.yml"
cleanup() { $COMPOSE --env-file "$ENV" down -v >/dev/null 2>&1; rm -f "$ENV"; }
trap cleanup EXIT

fail=0
check() { # 설명 실제 기대
  if [ "$2" = "$3" ]; then echo "  ok   $1: $2"; else echo "  FAIL $1: $2 (기대 $3)"; fail=1; fi
}
echo "서버 설치 키트"
if $COMPOSE --env-file deploy/server/.env.example config -q >/dev/null 2>&1; then got=시작함; else got=거부; fi
check "빈 설치 값(.env.example)으로는 시작하지 않음" "$got" 거부

$COMPOSE --env-file "$ENV" up -d --build --wait >/dev/null 2>&1 || { echo "  FAIL 키트로 띄우지 못함"; $COMPOSE --env-file "$ENV" logs --tail 30; exit 1; }
code() { curl -sk -o /dev/null -w '%{http_code}' "$@" || true; }
check "HTTPS 로 답함" "$(code https://localhost:10443/healthz)" 200
check "http 는 https 로 보냄" "$(code http://localhost:10080/)" 308
check "주변 조회는 로그인 필요" "$(code https://localhost:10443/api/nearby)" 401
check "교외(이 PC) → 관리자 화면" "$(code https://localhost:10443/admin/)" 403
check "DB 포트는 바깥에 열지 않음" "$(docker port $P-db-1 | wc -l | tr -d ' ')" 0
check "시연 모드로 동작" "$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' $P-app-1 | sed -n 's/^APP_MODE=//p')" demo
exit $fail
