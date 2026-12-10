#!/bin/sh
# R005: 교내 대역(ADMIN_ALLOWED_CIDRS) 밖에서 온 관리자 요청은 Caddy 가 앱에 닿기 전에 403 으로 막는다.
# make e2e 가 띄운 스택(campusmobility-e2e) 옆에, 허용 대역을 문서용 예시 대역(203.0.113.0/24)으로만 둔
# Caddy 를 하나 더 띄운다. 그러면 이 PC 에서 보낸 요청은 "교외"가 된다. 같은 Caddyfile 을 쓴다.
set -eu
NET=${E2E_NETWORK:-campusmobility-e2e_default}
INSIDE=${E2E_BASE_URL:-https://localhost:8443}
NAME=campusmobility-ipcheck
PORT=8444
OUTSIDE=https://localhost:$PORT

docker rm -f "$NAME" >/dev/null 2>&1 || true
docker run -d --name "$NAME" --network "$NET" -p "127.0.0.1:$PORT:443" \
  -e ADMIN_ALLOWED_CIDRS="203.0.113.0/24" \
  -v "$(pwd)/deploy/Caddyfile:/etc/caddy/Caddyfile:ro" caddy:2-alpine >/dev/null
trap 'docker rm -f "$NAME" >/dev/null 2>&1 || true' EXIT
# 앱이 내부 망에만 있으면(docker-compose.offline.yml) 확인용 Caddy 도 그 망에 붙인다.
APP_NET=${E2E_APP_NETWORK:-campusmobility-e2e_inside}
if docker network inspect "$APP_NET" >/dev/null 2>&1; then docker network connect "$APP_NET" "$NAME"; fi

code() { curl -sk -o /dev/null -w '%{http_code}' "$1" || true; }
tries=0
until [ "$(code "$OUTSIDE/healthz")" = 200 ]; do
  tries=$((tries + 1))
  if [ "$tries" -gt 30 ]; then echo "확인용 Caddy 가 준비되지 않음"; exit 1; fi
  sleep 1
done

fail=0
check() { # 설명 주소 기대코드
  got=$(code "$2")
  if [ "$got" = "$3" ]; then echo "  ok   $1: $got"; else echo "  FAIL $1: $got (기대 $3)"; fail=1; fi
}
echo "관리자 접속지 제한 (R005)"
check "교외 → 관리자 화면" "$OUTSIDE/admin/" 403
check "교외 → 관리자 화면(슬래시 없음)" "$OUTSIDE/admin" 403
check "교외 → 관리자 API" "$OUTSIDE/api/admin/dashboard" 403
check "교외 → 학생 화면" "$OUTSIDE/" 200
check "교외 → 주변 조회는 로그인 필요" "$OUTSIDE/api/nearby" 401
check "교내 → 관리자 화면" "$INSIDE/admin/" 200
check "교내 → 관리자 API 는 앱의 감사 경계까지 감(로그인 필요)" "$INSIDE/api/admin/dashboard" 401
exit $fail
