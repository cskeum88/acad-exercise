package app_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"campusmobility/cmd/server/app"
	fakeclock "campusmobility/internal/adapter/fake/clock"
)

func refresh(t *testing.T, a *app.App) {
	t.Helper()
	if err := a.Query.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// adminCount 는 감사 경계를 지난 관리자 요청 기록 수다.
func adminCount(t *testing.T, a *app.App) int {
	return count(t, a.DB, `SELECT count(*) FROM access_logs WHERE action = 'admin.request'`)
}

type errBody struct{ Code, Message string }

// ④-b: 관리자 로그인 → 관리자 화면 → 기기 등록·숨김·위치 → 시간 넘긴 이용 강제 종료 → 대시보드 → 규칙 → 영향받은 학생.
// 모든 관리자 요청은 감사 경계에서 먼저 기록된다.
func TestAdminOverHTTP(t *testing.T) {
	clk := fakeclock.New(time.Date(2026, 3, 2, 0, 30, 0, 0, time.UTC)) // 한국 시간 9시 30분
	a, srv := newApp(t, devCfg, app.Overrides{Clock: clk})
	admin, student := newClient(t, srv.URL), newClient(t, srv.URL)

	// 관리자는 관리자 화면으로, 학생은 학생 화면으로 간다.
	if res := admin.login("admin", "pw"); res.Request.URL.Path != "/admin/" {
		t.Fatalf("관리자 로그인 뒤 = %s", res.Request.URL)
	}
	if res := student.login("student-a", "pw"); res.Request.URL.Path != "/" {
		t.Fatalf("학생 로그인 뒤 = %s", res.Request.URL)
	}
	student.json("POST", "/api/me/consents", map[string]bool{"location": true, "license": true}, http.StatusNoContent, nil)
	before := adminCount(t, a)

	var dash struct {
		Devices struct{ Total, Available, Reserved, InUse, Hidden int }
		Today   struct {
			Rentals                    int
			PaidAmount, RefundedAmount int64
		}
		Unpaid struct {
			Count  int
			Amount int64
		}
		NeedsReview struct{ Attempts, Refunds int }
		Overdue     int
	}
	admin.json("GET", "/api/admin/dashboard", nil, http.StatusOK, &dash)
	if dash.Devices.Total != 8 || dash.Devices.Available != 8 || dash.Today.Rentals != 0 || dash.Overdue != 0 {
		t.Fatalf("대시보드 = %+v", dash)
	}

	// F15·F32: 등록하면 번호와 QR 주소를 받고, 학생 목록에 보인다.
	var nd struct{ ID, Number, Kind, QRURL string }
	admin.json("POST", "/api/admin/devices", map[string]any{"kind": "kickboard", "lat": 37.5658, "lng": 126.9779}, http.StatusCreated, &nd)
	if nd.Number != "K0006" || nd.Kind != "kickboard" || nd.QRURL != "/d/K0006" || nd.ID == "" {
		t.Fatalf("등록 = %+v", nd)
	}
	var eb errBody
	admin.json("POST", "/api/admin/devices", map[string]any{"kind": "scooter", "lat": 37.5658, "lng": 126.9779}, http.StatusBadRequest, &eb)
	admin.json("POST", "/api/admin/devices", map[string]any{"kind": "kickboard"}, http.StatusBadRequest, &eb)
	if eb.Code != "BAD_REQUEST" {
		t.Fatalf("위치 없는 등록 = %+v", eb)
	}
	refresh(t, a)
	var list nearby
	student.json("GET", "/api/nearby", nil, http.StatusOK, &list)
	if !list.has("K0006") {
		t.Fatal("등록한 기기가 학생 목록에 없음")
	}

	// F16: 숨기면 목록에서 빠지고, 운영 중으로 돌리면 다시 보인다.
	admin.json("PUT", "/api/admin/devices/"+nd.ID+"/status", map[string]string{"status": "repair"}, http.StatusNoContent, nil)
	refresh(t, a)
	student.json("GET", "/api/nearby", nil, http.StatusOK, &list)
	if list.has("K0006") {
		t.Fatal("수리 중인 기기가 학생 목록에 보임")
	}
	admin.json("PUT", "/api/admin/devices/"+nd.ID+"/status", map[string]string{"status": "reported"}, http.StatusBadRequest, &eb)
	admin.json("PUT", "/api/admin/devices/dev_x/status", map[string]string{"status": "repair"}, http.StatusNotFound, &eb)
	if eb.Code != "DEVICE_NOT_FOUND" {
		t.Fatalf("없는 기기 = %+v", eb)
	}
	admin.json("PUT", "/api/admin/devices/"+nd.ID+"/status", map[string]string{"status": "active"}, http.StatusNoContent, nil)
	admin.json("PUT", "/api/admin/devices/"+nd.ID+"/location", map[string]float64{"lat": 37.5661, "lng": 126.9772}, http.StatusNoContent, nil)
	admin.json("PUT", "/api/admin/devices/"+nd.ID+"/location", map[string]float64{"lat": 37.5661}, http.StatusBadRequest, nil)
	admin.json("PUT", "/api/admin/devices/dev_x/location", map[string]float64{"lat": 37.5661, "lng": 126.9772}, http.StatusNotFound, nil)
	var devs struct {
		Devices []struct {
			ID, Number, Kind, OpsStatus string
			Lat, Lng                    float64
			Rental                      *struct{ ID, Status, UserName string }
			Reports                     []any
		}
	}
	admin.json("GET", "/api/admin/devices", nil, http.StatusOK, &devs)
	if len(devs.Devices) != 9 {
		t.Fatalf("기기 = %d대", len(devs.Devices))
	}
	for _, d := range devs.Devices {
		if d.Number == "K0006" && (d.Lat != 37.5661 || d.Lng != 126.9772 || d.OpsStatus != "active" || d.Rental != nil || d.Reports == nil) {
			t.Fatalf("K0006 = %+v", d)
		}
	}

	// 학생이 K0001 을 타는 중이면 숨길 수 없다.
	var rsv checkoutBody
	student.json("POST", "/api/reservations", map[string]string{"deviceId": "dev_k0001"}, http.StatusCreated, &rsv)
	if got := student.payDemo(rsv, "success"); got != "done" {
		t.Fatalf("선결제 = %q", got)
	}
	student.json("POST", "/api/rentals/start", map[string]string{"code": "K0001"}, http.StatusOK, nil)
	admin.json("PUT", "/api/admin/devices/dev_k0001/status", map[string]string{"status": "repair"}, http.StatusConflict, &eb)
	if eb.Code != "DEVICE_BUSY" {
		t.Fatalf("이용 중 숨김 = %+v", eb)
	}
	admin.json("GET", "/api/admin/devices", nil, http.StatusOK, &devs)
	for _, d := range devs.Devices {
		if d.Number == "K0001" && (d.Rental == nil || d.Rental.Status != "in_use" || d.Rental.UserName == "") {
			t.Fatalf("이용 중 표시 = %+v", d.Rental)
		}
	}

	// F33: 최대 이용 시간(120분)을 넘기면 1분 안에(요청할 때마다 계산) 목록에 보인다.
	var over struct {
		Rentals []struct {
			ID, DeviceID, DeviceNumber, Kind, UserName, SubjectID string
			Minutes, MaxMinutes                                   int
			ExpectedExtra                                         int64
		}
	}
	clk.Advance(119 * time.Minute)
	admin.json("GET", "/api/admin/rentals/overdue", nil, http.StatusOK, &over)
	if len(over.Rentals) != 0 {
		t.Fatalf("119분 = %+v", over)
	}
	clk.Advance(time.Minute)
	admin.json("GET", "/api/admin/rentals/overdue", nil, http.StatusOK, &over)
	if len(over.Rentals) != 1 {
		t.Fatalf("120분 = %+v", over)
	}
	o := over.Rentals[0]
	if o.DeviceNumber != "K0001" || o.DeviceID != "dev_k0001" || o.SubjectID != "20260001" || o.UserName == "" ||
		o.Minutes != 120 || o.MaxMinutes != 120 || o.ExpectedExtra != 4500 {
		t.Fatalf("시간 초과 = %+v", o)
	}
	admin.json("GET", "/api/admin/dashboard", nil, http.StatusOK, &dash)
	if dash.Overdue != 1 || dash.Devices.InUse != 1 || dash.Devices.Available != 8 || dash.Today.Rentals != 1 || dash.Today.PaidAmount != rsv.Amount {
		t.Fatalf("이용 중 대시보드 = %+v", dash)
	}
	var fe struct {
		Minutes     int
		ExtraAmount int64
	}
	admin.json("POST", "/api/admin/rentals/"+o.ID+"/force-end", map[string]float64{"lat": 37.5662, "lng": 126.9778}, http.StatusOK, &fe)
	if fe.Minutes != 120 || fe.ExtraAmount != 4500 {
		t.Fatalf("강제 종료 = %+v", fe)
	}
	admin.json("POST", "/api/admin/rentals/"+o.ID+"/force-end", map[string]float64{"lat": 37.5662, "lng": 126.9778}, http.StatusConflict, &eb)
	if eb.Code != "NOT_IN_USE" {
		t.Fatalf("두 번 강제 종료 = %+v", eb)
	}
	admin.json("POST", "/api/admin/rentals/"+o.ID+"/force-end", map[string]float64{}, http.StatusBadRequest, nil)
	var me meBody
	student.json("GET", "/api/me/rental", nil, http.StatusOK, &me)
	if me.Rental != nil || me.Unpaid == nil || me.Unpaid.Amount != 4500 {
		t.Fatalf("강제 종료 뒤 학생 = %+v", me)
	}
	admin.json("GET", "/api/admin/dashboard", nil, http.StatusOK, &dash)
	if dash.Overdue != 0 || dash.Unpaid.Count != 1 || dash.Unpaid.Amount != 4500 || dash.Devices.InUse != 0 {
		t.Fatalf("강제 종료 뒤 대시보드 = %+v", dash)
	}

	// F19: 확인 필요 목록은 비어 있으면 빈 배열이다. 없는 건을 처리하면 409, 잘못된 결과 값은 400.
	res, b := admin.do("GET", "/api/admin/payments/needs-review", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(b, `"attempts":[]`) || !strings.Contains(b, `"refunds":[]`) {
		t.Fatalf("확인 필요 = %d %s", res.StatusCode, b)
	}
	admin.json("POST", "/api/admin/payments/pa_none/resolve", map[string]string{"result": "approved"}, http.StatusConflict, &eb)
	if eb.Code != "NOT_NEEDS_REVIEW" {
		t.Fatalf("없는 결제 = %+v", eb)
	}
	admin.json("POST", "/api/admin/payments/pa_none/resolve", map[string]string{"result": "maybe"}, http.StatusBadRequest, nil)
	admin.json("POST", "/api/admin/refunds/rf_none/resolve", map[string]string{"result": "done"}, http.StatusConflict, &eb)
	admin.json("POST", "/api/admin/refunds/rf_none/resolve", map[string]string{"result": "later"}, http.StatusBadRequest, nil)

	// F35: 현재 규칙과 반영 상태.
	var rv struct {
		Version     int
		AppliedAt   time.Time
		LastError   string
		LastErrorAt *time.Time
		Time        struct{ MaxUseMinutes int }
		License     struct{ RequiredKinds []string }
		Fees        map[string]struct{ PrepaidFee, ExtraFee int64 }
		Privacy     struct{ LocationRetentionDays int }
	}
	admin.json("GET", "/api/admin/rules", nil, http.StatusOK, &rv)
	if rv.Version != 1 || rv.AppliedAt.IsZero() || rv.LastError != "" || rv.LastErrorAt != nil || rv.Time.MaxUseMinutes != 120 ||
		len(rv.License.RequiredKinds) != 1 || rv.Fees["kickboard"].PrepaidFee != 1500 || rv.Privacy.LocationRetentionDays != 180 {
		t.Fatalf("규칙 = %+v", rv)
	}

	// F20: 사고 시간대에 진행 중이던 학생.
	var aff struct {
		Students []struct {
			UserID, SubjectID, Name string
			Rentals                 []struct{ ID, DeviceNumber, Status string }
		}
	}
	from, to := time.Date(2026, 3, 2, 1, 0, 0, 0, time.UTC), time.Date(2026, 3, 2, 1, 30, 0, 0, time.UTC)
	q := "?from=" + url.QueryEscape(from.Format(time.RFC3339)) + "&to=" + url.QueryEscape(to.Format(time.RFC3339))
	admin.json("GET", "/api/admin/incidents/affected"+q, nil, http.StatusOK, &aff)
	if len(aff.Students) != 1 || aff.Students[0].SubjectID != "20260001" || len(aff.Students[0].Rentals) != 1 ||
		aff.Students[0].Rentals[0].DeviceNumber != "K0001" || aff.Students[0].Rentals[0].Status != "force_ended" {
		t.Fatalf("영향받은 학생 = %+v", aff)
	}
	admin.json("GET", "/api/admin/incidents/affected?from=yesterday&to=now", nil, http.StatusBadRequest, nil)
	q = "?from=" + url.QueryEscape(to.Format(time.RFC3339)) + "&to=" + url.QueryEscape(from.Format(time.RFC3339))
	admin.json("GET", "/api/admin/incidents/affected"+q, nil, http.StatusBadRequest, nil)
	admin.json("GET", "/api/admin/nope", nil, http.StatusNotFound, nil)

	// 위의 관리자 요청 31건이 모두 기록됐다 (기록 누락 0건).
	if n := adminCount(t, a) - before; n != 31 {
		t.Fatalf("관리자 요청 기록 = %d건 (기대 31)", n)
	}
}

// 관리자 권한은 쿠키가 아니라 요청마다 DB 의 역할로 판단한다. 권한을 빼면 다음 요청부터 막힌다.
func TestAdminRoleIsRecheckedEveryRequest(t *testing.T) {
	a, srv := newApp(t, devCfg, app.Overrides{})
	admin := newClient(t, srv.URL)
	admin.login("admin", "pw")
	admin.json("GET", "/api/admin/rules", nil, http.StatusOK, nil)
	if _, err := a.DB.Exec(context.Background(), `UPDATE users SET role = 'student' WHERE subject_id = 'A0001'`); err != nil {
		t.Fatal(err)
	}
	var eb errBody
	admin.json("GET", "/api/admin/rules", nil, http.StatusForbidden, &eb)
	if eb.Code != "FORBIDDEN" {
		t.Fatalf("권한을 뺀 뒤 = %+v", eb)
	}
	if n := count(t, a.DB, `SELECT count(*) FROM access_logs WHERE target = 'GET /api/admin/rules' AND actor_role = 'student' AND NOT (detail->>'allowed')::bool`); n != 1 {
		t.Fatalf("거부 기록 = %d건", n)
	}
	if _, err := a.DB.Exec(context.Background(), `UPDATE users SET role = 'admin' WHERE subject_id = 'A0001'`); err != nil {
		t.Fatal(err)
	}
	admin.json("GET", "/api/admin/rules", nil, http.StatusOK, nil)
	// 계정이 없어진 세션은 관리자가 아니다.
	if _, err := a.DB.Exec(context.Background(), `UPDATE users SET subject_id = 'gone', role = 'student' WHERE subject_id = 'A0001'`); err != nil {
		t.Fatal(err)
	}
	admin.json("GET", "/api/admin/rules", nil, http.StatusForbidden, nil)
}

// 로그아웃하면 세션 쿠키가 지워지고, 다음 요청은 로그인이 필요하다.
func TestLogout(t *testing.T) {
	_, srv := newApp(t, devCfg, app.Overrides{})
	s := newClient(t, srv.URL)
	s.login("student-a", "pw")
	s.json("GET", "/api/me/rental", nil, http.StatusOK, nil)
	res, _ := s.do("POST", "/auth/logout", nil)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("로그아웃 = %d", res.StatusCode)
	}
	cleared := false
	for _, c := range res.Cookies() {
		if c.Name == "cm_session" && c.MaxAge < 0 && c.HttpOnly && c.Path == "/" {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("세션 쿠키를 지워야 함: %v", res.Header["Set-Cookie"])
	}
	s.json("GET", "/api/me/rental", nil, http.StatusUnauthorized, nil)
	if res, _ := newClient(t, srv.URL).do("POST", "/auth/logout", nil); res.StatusCode != http.StatusNoContent {
		t.Fatal("로그인하지 않아도 204")
	}
	if res, _ := s.do("GET", "/auth/logout", nil); res.StatusCode == http.StatusNoContent {
		t.Fatal("로그아웃은 POST 로만 (링크로 로그아웃되지 않게)")
	}
}

// 관리자 화면은 /admin/ 에서 열린다. 화면 파일은 공개이고 데이터는 감사 경계를 지난 API 로만 받는다.
func TestAdminScreenIsServed(t *testing.T) {
	_, srv := newApp(t, devCfg, app.Overrides{})
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := noFollow.Get(srv.URL + "/admin")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusMovedPermanently || res.Header.Get("Location") != "/admin/" {
		t.Fatalf("/admin = %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	c := newClient(t, srv.URL)
	for _, p := range []string{"/admin/", "/admin/devices"} {
		res, body := c.do("GET", p, nil)
		switch res.StatusCode {
		case http.StatusOK:
			if !strings.Contains(body, "/admin/assets/") {
				t.Fatalf("%s 은 관리자 화면이어야 함: %.200s", p, body)
			}
		case http.StatusServiceUnavailable: // 화면을 빌드하지 않은 채 돌린 테스트
			if !strings.Contains(body, "make web") {
				t.Fatalf("%s = %s", p, body)
			}
		default:
			t.Fatalf("%s = %d", p, res.StatusCode)
		}
	}
	if res, _ := c.do("GET", "/admin/assets", nil); res.StatusCode == http.StatusOK && strings.Contains(res.Header.Get("Content-Type"), "text/html") {
		// 폴더 목록 대신 화면(index.html)을 준다.
		return
	} else if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("/admin/assets = %d", res.StatusCode)
	}
}

// F23·F24: 등록된 단말의 위치만 받고, 학생 목록에 다음 정류장·도착 예상·끊김을 보인다.
func TestShuttleOverHTTP(t *testing.T) {
	clk := fakeclock.New(time.Date(2026, 3, 2, 0, 30, 0, 0, time.UTC))
	cfg := devCfg
	cfg.DemoShuttleKey = "demo-key"
	a, srv := newApp(t, cfg, app.Overrides{Clock: clk})
	send := func(key, body string) int {
		req, _ := http.NewRequest("POST", srv.URL+"/ingest/shuttles", strings.NewReader(body))
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	pos := fmt.Sprintf(`{"lat":37.564965,"lng":126.976,"sentAt":%q}`, clk.Now().Format(time.RFC3339))
	for _, c := range []struct {
		key, body string
		want      int
	}{
		{"", pos, http.StatusUnauthorized},
		{"wrong", pos, http.StatusUnauthorized},
		{"demo-key", `{"lat":`, http.StatusBadRequest},
		{"demo-key", `{"lat":0,"lng":0}`, http.StatusBadRequest},
		{"demo-key", pos, http.StatusNoContent},
	} {
		if got := send(c.key, c.body); got != c.want {
			t.Errorf("키 %q 본문 %s = %d (기대 %d)", c.key, c.body, got, c.want)
		}
	}
	s := newClient(t, srv.URL)
	s.login("student-a", "pw")
	var list struct {
		Shuttles []struct {
			RouteID, RouteName, NextStop string
			Lat, Lng                     float64
			EtaMinutes                   int
			Stale                        bool
		}
	}
	refresh(t, a)
	s.json("GET", "/api/nearby", nil, http.StatusOK, &list)
	if len(list.Shuttles) != 1 {
		t.Fatalf("셔틀 = %+v", list)
	}
	if v := list.Shuttles[0]; v.RouteID != "R1" || v.RouteName != "캠퍼스 순환" || v.NextStop != "체육관" || v.EtaMinutes != 1 || v.Stale || v.Lat != 37.564965 {
		t.Fatalf("셔틀 = %+v", v)
	}
	clk.Advance(31 * time.Second)
	refresh(t, a)
	s.json("GET", "/api/nearby", nil, http.StatusOK, &list)
	if !list.Shuttles[0].Stale {
		t.Fatal("30초 넘게 안 오면 위치 정보 지연")
	}
}

// 실서비스 모드에서는 시연용 셔틀 단말을 켤 수 없다 (원칙 16). 단말은 shuttlectl 로 등록한다.
func TestProdRefusesDemoShuttle(t *testing.T) {
	cfg := app.Config{Mode: "prod", AuthAdapter: "sso", PaymentAdapter: "toss", TossClientKey: "ck", TossSecretKey: "sk",
		DatabaseURL: "x", PollSeconds: 5, SessionSecret: []byte(strings.Repeat("s", 32)), DemoShuttleKey: "k"}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "DEMO_SHUTTLE_KEY") {
		t.Fatalf("시연용 셔틀 키를 받아들임: %v", err)
	}
}
