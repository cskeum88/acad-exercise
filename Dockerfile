# 학생 화면을 빌드해 Go 실행 파일 하나에 넣는다 (validation-report.md 기술 스택).
FROM node:24-alpine AS web
WORKDIR /src/web/student
COPY web/student/package.json web/student/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/student/ ./
RUN npm run build

FROM golang:1.25-alpine AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations
COPY web/embed.go ./web/embed.go
COPY --from=web /src/web/student/dist ./web/student/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=server /out/server /server
EXPOSE 8080
HEALTHCHECK --interval=5s --timeout=3s --retries=12 CMD ["/server", "healthcheck"]
ENTRYPOINT ["/server"]
