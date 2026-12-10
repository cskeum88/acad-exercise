package app

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	fakeauth "campusmobility/internal/adapter/fake/auth"
	fakepay "campusmobility/internal/adapter/fake/payment"
	"campusmobility/internal/adapter/postgres"
	"campusmobility/internal/adapter/rulefile"
	"campusmobility/internal/adapter/sysclock"
	"campusmobility/internal/adapter/toss"
	"campusmobility/internal/admin"
	"campusmobility/internal/audit"
	"campusmobility/internal/entry/api"
	"campusmobility/internal/entry/auditgate"
	"campusmobility/internal/entry/authmw"
	"campusmobility/internal/entry/demo"
	"campusmobility/internal/entry/inbound"
	"campusmobility/internal/entry/scheduler"
	"campusmobility/internal/payment"
	"campusmobility/internal/port/auth"
	"campusmobility/internal/port/clock"
	portpay "campusmobility/internal/port/payment"
	"campusmobility/internal/port/rulesource"
	"campusmobility/internal/query"
	"campusmobility/internal/rental"
	"campusmobility/internal/rules"
	"campusmobility/internal/shuttle"
	"campusmobility/internal/user"
	"campusmobility/migrations"
	"campusmobility/web"
)

// 결제 흐름의 설계 상수 (validation-report.md AD-I002 분석, implementation-plan.md 3.5).
// 운영 담당자가 바꾸는 운영 규칙이 아니라서 규칙 파일에 두지 않는다.
const (
	approveTimeout  = 60 * time.Second
	waitForResult   = 5 * time.Second
	reconcileAfter  = 60 * time.Second
	reviewAfter     = 5 * time.Minute
	reconcileEvery  = time.Minute
	expireEvery     = time.Minute // 3분·5분 초과를 1분 안에 처리 (AD-I003)
	snapshotEvery   = 2 * time.Second
	sessionLifetime = 12 * time.Hour
	purgeEvery      = time.Minute // 보관 기간이 지난 반납 위치 파기 (F22)

	// 셔틀 (implementation-plan.md 3.4): 30초 동안 위치가 안 오면 "위치 정보 지연", 도착 예상은 분당 250m.
	shuttleStaleAfter = 30 * time.Second
	shuttleSpeed      = 250.0
)

// Overrides 는 테스트가 바꿔 끼우는 부품이다. 비어 있으면 실제 부품을 쓴다.
type Overrides struct {
	DB         *postgres.DB
	Clock      clock.Clock
	RuleSource rulesource.Source
	Insecure   bool   // 세션 쿠키의 Secure 속성을 끈다 (http 테스트 서버용)
	TossAPI    string // 토스 API 주소 (테스트용 가짜 서버). 비면 실제 주소
}

// App 은 조립된 서버다.
type App struct {
	Handler http.Handler
	DB      *postgres.DB
	Payment *payment.Module
	Rental  *rental.Module
	Query   *query.Module
	Shuttle *shuttle.Module
	Admin   *admin.Module
	Rules   *rules.Module
	Users   *user.Module
	FakePay *fakepay.Gateway // 가짜 결제를 쓸 때만 있다
	Jobs    []scheduler.Job
	ownDB   bool
}

// New 는 설정대로 모듈과 어댑터를 조립한다. DB 마이그레이션과 첫 목록 만들기까지 마친다.
func New(ctx context.Context, cfg Config, o Overrides) (*App, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	a := &App{}
	clk := o.Clock
	if clk == nil {
		clk = sysclock.Clock{}
	}
	a.DB = o.DB
	if a.DB == nil {
		db, err := postgres.Open(ctx, cfg.DatabaseURL, "")
		if err != nil {
			return nil, err
		}
		a.DB, a.ownDB = db, true
		if err := db.Migrate(ctx, migrations.FS); err != nil {
			db.Close()
			return nil, err
		}
	}
	src := o.RuleSource
	if src == nil {
		src = rulefile.Source{Dir: cfg.RulesDir}
	}
	// 운영 규칙: 파일이 틀려도 DB 에 마지막 정상 규칙이 있으면 그것으로 시작한다 (원칙 11).
	rulesMod, err := rules.Open(ctx, src, a.DB, clk)
	if err != nil {
		a.Close()
		return nil, err
	}
	a.Rules = rulesMod

	// 외부 연동 어댑터. Validate 가 실서비스 모드의 대역과 빠진 키를 이미 막았다.
	var fakeAuth *fakeauth.Provider
	var authProvider auth.Provider
	switch cfg.AuthAdapter {
	case "fake":
		fakeAuth = fakeauth.New()
		authProvider = fakeAuth
	}
	var gateway portpay.Gateway
	payCfg := payment.Config{
		ApproveTimeout: approveTimeout, WaitForResult: waitForResult, ReconcileAfter: reconcileAfter, ReviewAfter: reviewAfter,
	}
	switch cfg.PaymentAdapter {
	case "fake":
		a.FakePay = fakepay.New()
		gateway = a.FakePay
		payCfg.CheckoutKind, payCfg.DemoCheckoutURL = "demo", "/demo/pay"
	case "toss":
		gateway = toss.New(toss.Config{SecretKey: cfg.TossSecretKey, BaseURL: o.TossAPI})
		payCfg.CheckoutKind, payCfg.TossClientKey = "toss", cfg.TossClientKey
	}

	auditMod := audit.New(clk)
	a.Users = user.New(a.DB, clk, rulesMod)
	a.Payment = payment.New(a.DB, gateway, clk, payCfg)
	a.Rental = rental.New(a.DB, clk, rental.Deps{Rules: rulesMod, Payment: a.Payment, Eligible: a.Users, Audit: auditMod})
	a.Payment.SetGate(a.Rental)
	a.Shuttle = shuttle.New(a.DB, clk, shuttle.Config{StaleAfter: shuttleStaleAfter, SpeedMetersPerMin: shuttleSpeed})
	a.Query = query.New(a.Rental, a.Shuttle, rulesMod, clk, cfg.PollSeconds)
	a.Admin = admin.New(a.Rental, a.Payment, rulesMod, a.Users, clk, cfg.PublicBaseURL)

	if cfg.Mode != "prod" {
		if err := a.Rental.EnsureDemoDevices(ctx); err != nil {
			a.Close()
			return nil, err
		}
		if cfg.DemoShuttleKey != "" {
			if err := a.Shuttle.EnsureDemo(ctx, cfg.DemoShuttleKey); err != nil {
				a.Close()
				return nil, err
			}
		}
	}
	if err := a.Query.Refresh(ctx); err != nil {
		a.Close()
		return nil, err
	}

	sessions := authmw.NewManager(cfg.SessionSecret, clk, sessionLifetime, !o.Insecure)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	(&authmw.Login{Provider: authProvider, Users: a.Users, Sessions: sessions}).Register(mux)
	(&api.API{Rentals: a.Rental, Payments: a.Payment, Users: a.Users, Query: a.Query, Sessions: sessions}).Register(mux)
	(&inbound.Payments{Payment: a.Payment}).Register(mux)
	(&inbound.Shuttles{Shuttle: a.Shuttle}).Register(mux)
	(&demo.Demo{Auth: fakeAuth, Pay: a.FakePay, Password: cfg.DemoPassword}).Register(mux)
	// 관리자 API 는 모두 감사 경계를 지난다: 기록 → 관리자 확인(DB 역할) → 관리 모듈.
	gate := &auditgate.Gate{Sessions: sessions, Audit: auditMod, DB: a.DB, Users: a.Users}
	mux.Handle("/api/admin/", gate.Wrap(auditgate.AdminRoutes(a.Admin)))
	mux.Handle("/admin/", adminApp())
	mux.Handle("GET /admin", http.RedirectHandler("/admin/", http.StatusMovedPermanently))
	mux.Handle("/", studentApp())
	a.Handler = mux

	a.Jobs = []scheduler.Job{
		{Name: "결제 대사", Every: reconcileEvery, Run: func(ctx context.Context) error { _, err := a.Payment.Reconcile(ctx); return err }},
		// 시간 지난 예약을 끝내고(환불은 기록만), 같은 주기에 기록된 환불을 토스에 요청한다 (AD-I003: 1분 안에).
		{Name: "시간 초과 정리", Every: expireEvery, Run: func(ctx context.Context) error {
			_, expErr := a.Rental.ExpireOverdue(ctx)
			_, refErr := a.Payment.ProcessRefunds(ctx)
			return errors.Join(expErr, refErr)
		}},
		{Name: "조회 목록", Every: snapshotEvery, Run: a.Query.Refresh},
		{Name: "위치정보 파기", Every: purgeEvery, Run: func(ctx context.Context) error {
			n, err := a.Rental.PurgeLocations(ctx)
			if n > 0 {
				slog.Info("보관 기간이 지난 반납 위치를 파기함", "count", n)
			}
			return err
		}},
		{Name: "운영 규칙", Every: rules.ReloadInterval, Run: rulesMod.Reload},
	}
	return a, nil
}

// Close 는 뒤에서 진행 중인 승인을 기다린 뒤 DB 를 닫는다.
func (a *App) Close() {
	if a.Payment != nil {
		a.Payment.Wait()
	}
	if a.ownDB && a.DB != nil {
		a.DB.Close()
	}
}

// studentApp 은 빌드된 학생 화면을 보여 준다. 없는 경로는 index.html 로 보낸다(화면 안에서 처리, 예: QR 주소 /d/K0001).
func studentApp() http.Handler {
	return spa(web.Student, "student/dist/app", "/", "학생")
}

// adminApp 은 빌드된 관리자 화면을 /admin/ 에서 보여 준다. 화면은 공개 파일이고, 데이터는 감사 경계를 지난 API 로만 받는다.
func adminApp() http.Handler {
	return spa(web.Admin, "admin/dist/app", "/admin/", "관리자")
}

// spa 는 한 화면 앱을 prefix 아래에서 보여 준다.
func spa(fsys fs.FS, dir, prefix, name string) http.Handler {
	dist, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	files := http.StripPrefix(strings.TrimSuffix(prefix, "/"), http.FileServerFS(dist))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// API 와 시연용 화면 주소는 화면으로 넘기지 않는다. 꺼진 대역의 시연용 화면은 404 다.
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/demo/") {
			http.NotFound(w, r)
			return
		}
		index, err := fs.ReadFile(dist, "index.html")
		if err != nil {
			slog.Warn(name + " 화면이 빌드되지 않음")
			http.Error(w, name+" 화면이 빌드되지 않았습니다. make web 을 실행한 뒤 서버를 다시 빌드하세요.", http.StatusServiceUnavailable)
			return
		}
		p := strings.TrimPrefix(r.URL.Path, prefix)
		if p != "" && p != "index.html" {
			if st, err := fs.Stat(dist, p); err == nil && !st.IsDir() {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				files.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}
