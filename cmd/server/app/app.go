package app

import (
	"context"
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
	"campusmobility/internal/entry/api"
	"campusmobility/internal/entry/authmw"
	"campusmobility/internal/entry/demo"
	"campusmobility/internal/entry/inbound"
	"campusmobility/internal/entry/scheduler"
	"campusmobility/internal/payment"
	"campusmobility/internal/port/clock"
	"campusmobility/internal/port/rulesource"
	"campusmobility/internal/query"
	"campusmobility/internal/rental"
	"campusmobility/internal/rules"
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
	snapshotEvery   = 2 * time.Second
	sessionLifetime = 12 * time.Hour
)

// Overrides 는 테스트가 바꿔 끼우는 부품이다. 비어 있으면 실제 부품을 쓴다.
type Overrides struct {
	DB         *postgres.DB
	Clock      clock.Clock
	RuleSource rulesource.Source
	Insecure   bool // 세션 쿠키의 Secure 속성을 끈다 (http 테스트 서버용)
}

// App 은 조립된 서버다.
type App struct {
	Handler http.Handler
	DB      *postgres.DB
	Payment *payment.Module
	Rental  *rental.Module
	Query   *query.Module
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
	rulesMod, err := rules.Load(ctx, src)
	if err != nil {
		a.Close()
		return nil, err
	}

	// 외부 연동 어댑터. Validate 가 실서비스 모드의 대역을 이미 막았다.
	authProvider := fakeauth.New()
	a.FakePay = fakepay.New()

	a.Payment = payment.New(a.DB, a.FakePay, clk, payment.Config{
		CheckoutKind: "demo", DemoCheckoutURL: "/demo/pay",
		ApproveTimeout: approveTimeout, WaitForResult: waitForResult, ReconcileAfter: reconcileAfter, ReviewAfter: reviewAfter,
	})
	a.Rental = rental.New(a.DB, clk, rulesMod, a.Payment)
	a.Payment.SetGate(a.Rental)
	users := user.New(a.DB, clk)
	a.Query = query.New(a.Rental, rulesMod, clk, cfg.PollSeconds)

	if cfg.Mode != "prod" {
		if err := a.Rental.EnsureDemoDevices(ctx); err != nil {
			a.Close()
			return nil, err
		}
	}
	if err := a.Query.Refresh(ctx); err != nil {
		a.Close()
		return nil, err
	}

	sessions := authmw.NewManager(cfg.SessionSecret, clk, sessionLifetime, !o.Insecure)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	(&authmw.Login{Provider: authProvider, Users: users, Sessions: sessions}).Register(mux)
	(&api.API{Rentals: a.Rental, Query: a.Query, Sessions: sessions}).Register(mux)
	(&inbound.Payments{Payment: a.Payment}).Register(mux)
	(&demo.Demo{Auth: authProvider, Pay: a.FakePay, Password: cfg.DemoPassword}).Register(mux)
	mux.Handle("/", studentApp())
	a.Handler = mux

	a.Jobs = []scheduler.Job{
		{Name: "결제 대사", Every: reconcileEvery, Run: func(ctx context.Context) error { _, err := a.Payment.Reconcile(ctx); return err }},
		{Name: "조회 목록", Every: snapshotEvery, Run: a.Query.Refresh},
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

// studentApp 은 빌드된 학생 화면을 보여 준다. 없는 경로는 index.html 로 보낸다(화면 안에서 처리).
func studentApp() http.Handler {
	dist, err := fs.Sub(web.Student, "student/dist/app")
	if err != nil {
		panic(err)
	}
	files := http.FileServerFS(dist)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		index, err := fs.ReadFile(dist, "index.html")
		if err != nil {
			slog.Warn("학생 화면이 빌드되지 않음")
			http.Error(w, "화면이 빌드되지 않았습니다. make web 을 실행한 뒤 서버를 다시 빌드하세요.", http.StatusServiceUnavailable)
			return
		}
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" && p != "index.html" {
			if f, err := dist.Open(p); err == nil {
				_ = f.Close()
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
