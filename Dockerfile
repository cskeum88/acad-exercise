# 학생 화면과 관리자 화면을 빌드해 Go 실행 파일 하나에 넣는다 (validation-report.md 기술 스택).
# 두 화면은 web/shared 의 가상 캠퍼스 지도를 같이 쓴다.
FROM node:24-alpine AS web
WORKDIR /src/web
COPY web/student/package.json web/student/package-lock.json ./student/
COPY web/admin/package.json web/admin/package-lock.json ./admin/
RUN npm --prefix student ci --no-audit --no-fund && npm --prefix admin ci --no-audit --no-fund
COPY web/shared ./shared
COPY web/student ./student
COPY web/admin ./admin
RUN npm --prefix student run build && npm --prefix admin run build

FROM golang:1.25-alpine AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations
COPY web/embed.go ./web/embed.go
COPY --from=web /src/web/student/dist ./web/student/dist
COPY --from=web /src/web/admin/dist ./web/admin/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/shuttle-sim ./cmd/shuttle-sim

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=server /out/server /server
COPY --from=server /out/shuttle-sim /shuttle-sim
EXPOSE 8080
HEALTHCHECK --interval=5s --timeout=3s --retries=12 CMD ["/server", "healthcheck"]
ENTRYPOINT ["/server"]
