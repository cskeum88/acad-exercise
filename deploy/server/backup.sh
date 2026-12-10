#!/bin/sh
# DB 백업 (손으로 돌린다. 매일 자동 백업은 Phase 2, R004). 저장소 맨 위 폴더에서: sh deploy/server/backup.sh
# deploy/server/backups/campus-날짜.sql.gz 로 남긴다. 되살리기는 README.md 의 "백업과 되살리기".
set -eu
cd "$(dirname "$0")/../.."
mkdir -p deploy/server/backups
out="deploy/server/backups/campus-$(date +%Y%m%d-%H%M%S).sql.gz"
docker compose -f deploy/docker-compose.yml -f deploy/server/docker-compose.server.yml --env-file deploy/server/.env \
  exec -T db pg_dump -U campus -d campus --clean --if-exists | gzip > "$out"
echo "백업: $out ($(du -h "$out" | cut -f1))"
