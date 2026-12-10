# 사용법: make test lint typecheck arch
GO_PKGS := ./cmd/... ./internal/... ./migrations/... ./web/... ./tools/...
GO_DIRS := cmd internal migrations web/embed.go tools
COMPOSE := docker compose -f deploy/docker-compose.yml

.PHONY: test cover lint typecheck arch web build db-up up down e2e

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
E2E_COMPOSE := HTTPS_PORT=8443 DB_PORT=5433 docker compose -p campusmobility-e2e -f deploy/docker-compose.yml
e2e:
	@[ -d test/e2e/node_modules ] || npm --prefix test/e2e ci --no-audit --no-fund
	$(E2E_COMPOSE) up -d --build --wait
	E2E_BASE_URL=https://localhost:8443 npm --prefix test/e2e test; status=$$?; \
	E2E_BASE_URL=https://localhost:8443 sh test/admin-ip.sh || status=1; \
	$(E2E_COMPOSE) down -v; exit $$status
