#!/bin/sh
# 설치 전 점검. 저장소 맨 위 폴더에서: sh deploy/server/check.sh
# .env 의 필수 값, 도메인이 이 서버를 가리키는지, 80·443 포트, Docker Compose 설정과 Caddy 설정을 확인한다.
set -u
cd "$(dirname "$0")/../.." || exit 1
ENV=deploy/server/.env
COMPOSE="docker compose -f deploy/docker-compose.yml -f deploy/server/docker-compose.server.yml --env-file $ENV"
fail=0
ok() { echo "  ok   $1"; }
bad() { echo "  FAIL $1"; fail=1; }
warn() { echo "  주의 $1"; }

echo "설치 전 점검"
command -v docker >/dev/null 2>&1 && ok "docker 있음" || bad "docker 가 없어요 (Docker Engine 과 Compose 플러그인을 설치하세요)"
docker compose version >/dev/null 2>&1 && ok "docker compose 있음" || bad "docker compose 플러그인이 없어요"
[ -f "$ENV" ] || { bad "$ENV 가 없어요: cp deploy/server/.env.example $ENV 후 채우세요"; exit 1; }

get() { sed -n "s/^$1=//p" "$ENV" | tail -1; }
for k in SITE_ADDRESS ADMIN_ALLOWED_CIDRS DEMO_PASSWORD SESSION_SECRET DB_PASSWORD DEMO_SHUTTLE_KEY; do
  [ -n "$(get "$k")" ] && ok "$k 채움" || bad "$k 가 비어 있어요"
done
[ "$(get SESSION_SECRET | wc -c)" -gt 32 ] || bad "SESSION_SECRET 이 너무 짧아요 (32바이트 이상)"
[ "$(get DEMO_PASSWORD)" = demo1234 ] && bad "DEMO_PASSWORD 가 개발용 기본값이에요"
if [ "$(get PAYMENT_ADAPTER)" = toss ]; then
  [ -n "$(get TOSS_CLIENT_KEY)" ] && [ -n "$(get TOSS_SECRET_KEY)" ] && ok "토스 키 채움" || bad "PAYMENT_ADAPTER=toss 인데 토스 키가 비어 있어요"
fi

site=$(get SITE_ADDRESS)
if [ -n "$site" ] && [ "$site" != localhost ]; then
  dns=$(getent hosts "$site" 2>/dev/null | awk '{print $1}' | head -1)
  me=$(curl -fsS --max-time 5 https://api.ipify.org 2>/dev/null || true)
  if [ -z "$dns" ]; then bad "$site 의 DNS 를 찾지 못했어요"
  elif [ -n "$me" ] && [ "$dns" != "$me" ]; then warn "$site 가 $dns 를 가리키는데 이 서버의 공인 IP 는 $me 예요 (NAT 뒤라면 괜찮을 수 있어요)"
  else ok "$site → $dns"; fi
fi
for port in 80 443; do
  if command -v ss >/dev/null 2>&1 && ss -ltn "sport = :$port" 2>/dev/null | grep -q LISTEN; then
    docker ps --format '{{.Names}} {{.Ports}}' | grep -q "campusmobility-caddy.*:$port->" && ok "$port 포트: 이미 이 서비스가 쓰는 중" || bad "$port 포트를 다른 프로그램이 쓰고 있어요"
  else ok "$port 포트 비어 있음"; fi
done

$COMPOSE config -q && ok "Compose 설정" || bad "Compose 설정 오류 (위 메시지 참고)"
docker run --rm -e SITE_ADDRESS="$site" -e ADMIN_ALLOWED_CIDRS="$(get ADMIN_ALLOWED_CIDRS)" \
  -v "$(pwd)/deploy/Caddyfile:/etc/caddy/Caddyfile:ro" caddy:2-alpine caddy validate --config /etc/caddy/Caddyfile >/dev/null 2>&1 \
  && ok "Caddy 설정" || bad "Caddy 설정 오류: docker run 으로 caddy validate 를 직접 돌려 보세요"

[ $fail = 0 ] && echo "점검 통과. 설치: $COMPOSE up -d --build" || echo "점검 실패. 위의 FAIL 을 고친 뒤 다시 돌리세요"
exit $fail
