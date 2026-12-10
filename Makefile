# 사용법: make test lint typecheck arch
GO_PKGS := ./cmd/... ./internal/... ./migrations/... ./web/... ./tools/...
GO_DIRS := cmd internal migrations web/embed.go tools
COMPOSE := docker compose -f deploy/docker-compose.yml

.PHONY: test cover lint typecheck arch web build db-up up down e2e rehearsal load server-kit

## 테스트 DB(실제 PostgreSQL)를 띄운다. 동시 예약·결제 일치 테스트는 대역 DB 로 돌리지 않는다.
db-up:
	$(COMPOSE) up -d --wait db

test: db-up
	go test -count=1 $(GO_PKGS)

## 문장 커버리지 (implementation-plan.md 4절: 대상은 internal/ 전체, 목표 80%)
## cmd/server/app 의 HTTP 경로 테스트도 internal/ 을 지나므로 함께 돌린다.
## 테스트 파일이 있는 패키지만 실행한다. 자동으로 받은 Go 툴체인에는 covdata 도구가 없어서,
## 테스트 없는 패키지를 -cover 로 돌리면 실패한다(대상 측정에는 영향 없음).
TESTED_PKGS = $(shell go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' ./cmd/... ./internal/...)
cover: db-up
	go test -count=1 -coverpkg=./internal/... -coverprofile=cover.out $(TESTED_PKGS)
	@go tool cover -func=cover.out | tail -1

lint:
	@out="$$(gofmt -l $(GO_DIRS))"; if [ -n "$$out" ]; then echo "gofmt 필요:"; echo "$$out"; exit 1; fi
	go vet $(GO_PKGS)

WEB_APPS := web/student web/admin

typecheck:
	@for d in $(WEB_APPS) test/e2e; do [ -d $$d/node_modules ] || npm --prefix $$d ci --no-audit --no-fund || exit 1; done
	npm --prefix web/student run typecheck
	npm --prefix web/admin run typecheck
	npm --prefix test/e2e run typecheck

## 의존 규칙 검사 (implementation-plan.md 5절)
arch:
	go run ./tools/archcheck

web:
	@for d in $(WEB_APPS); do [ -d $$d/node_modules ] || npm --prefix $$d ci --no-audit --no-fund || exit 1; done
	npm --prefix web/student run build
	npm --prefix web/admin run build

build: web
	go build -o bin/server ./cmd/server

## caddy + app + postgres 를 띄운다. https://localhost (시연 비밀번호 기본값 demo1234)
up:
	$(COMPOSE) up -d --build --wait

down:
	$(COMPOSE) down

## Walking Skeleton·관리자·셔틀 시나리오를 실제 브라우저(Chrome)로 끝까지 돌리고, 관리자 접속지 제한을 확인한다.
## 시연용 스택(make up)의 데이터와 섞이지 않게, 빈 DB 로 따로 띄워 돌린 뒤 지운다.
# e2e 와 리허설은 외부로 나가는 길이 없는 망에서 돈다 (deploy/docker-compose.offline.yml, AD-T001).
E2E_COMPOSE := HTTPS_PORT=8443 DB_PORT=5433 docker compose -p campusmobility-e2e -f deploy/docker-compose.yml -f deploy/docker-compose.offline.yml
e2e:
	@[ -d test/e2e/node_modules ] || npm --prefix test/e2e ci --no-audit --no-fund
	$(E2E_COMPOSE) up -d --build --wait
	E2E_BASE_URL=https://localhost:8443 npm --prefix test/e2e test -- --project=e2e; status=$$?; \
	E2E_BASE_URL=https://localhost:8443 sh test/admin-ip.sh || status=1; \
	$(E2E_COMPOSE) down -v; exit $$status

# 시연 리허설: 시간 값을 줄인 규칙(test/rehearsal/rules)으로 새 스택을 띄워 S1~S13 을 휴대폰 화면으로 돈다. 빌드 빼고 약 3분.
REHEARSAL_COMPOSE := HTTPS_PORT=9443 DB_PORT=5434 docker compose -p campusmobility-rehearsal -f deploy/docker-compose.yml -f deploy/docker-compose.offline.yml -f test/rehearsal/docker-compose.rehearsal.yml
rehearsal:
	@[ -d test/e2e/node_modules ] || npm --prefix test/e2e ci --no-audit --no-fund
	$(REHEARSAL_COMPOSE) up -d --build --wait
	E2E_BASE_URL=https://localhost:9443 npm --prefix test/e2e test -- --project=rehearsal; status=$$?; \
	$(REHEARSAL_COMPOSE) down -v; exit $$status

# 조회 속도 (AD-P001): 시연용 스택(make up)에 학생 2천 명의 폴링을 k6 컨테이너로 보낸다. 약 3분 30초.
# 결과 요약은 test/load/result.json 에 남는다. 사용자 수·유지 시간: make load USERS=500 HOLD=30s
USERS ?= 2000
HOLD ?= 2m
load:
	@ip=$$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' campusmobility-caddy-1 2>/dev/null) && [ -n "$$ip" ] \
	  || { echo "시연용 스택이 떠 있지 않아요. 먼저 make up"; exit 1; }; \
	docker run --rm --network campusmobility_default -v "$(CURDIR)/test/load:/scripts" \
	  -e TARGET_IP=$$ip -e USERS=$(USERS) -e HOLD=$(HOLD) -e DEMO_PASSWORD=$${DEMO_PASSWORD:-demo1234} \
	  grafana/k6:latest run --summary-export=/scripts/result.json /scripts/nearby.js

# 서버 설치 키트(deploy/server) 시험: 키트 그대로 이 PC 에 따로 띄워(10080, 10443) 확인하고 지운다.
server-kit:
	sh test/server-kit.sh
