// Package demo 는 시연용 화면이다. 가짜 로그인 화면과 가짜 결제창을 보여 준다.
// 개발·시연 모드에서만 등록하고, 대역 어댑터만 참조한다 (의존 규칙 8).
package demo

import (
	"crypto/subtle"
	"html/template"
	"net/http"
	"net/url"
	"strconv"

	fakeauth "campusmobility/internal/adapter/fake/auth"
	fakepay "campusmobility/internal/adapter/fake/payment"
)

// Demo 는 시연용 화면이다.
type Demo struct {
	Auth     *fakeauth.Provider
	Pay      *fakepay.Gateway
	Password string // 시연 비밀번호 (R006)
}

// Register 는 켜진 대역에 맞춰 /demo/login 과 /demo/pay 를 등록한다.
// 가짜 로그인이 꺼져 있으면(Auth 가 nil) 로그인 화면을, 가짜 결제가 꺼져 있으면(Pay 가 nil) 결제창을 열지 않는다.
func (d *Demo) Register(mux *http.ServeMux) {
	if d.Auth != nil {
		mux.HandleFunc("GET /demo/login", d.loginForm)
		mux.HandleFunc("POST /demo/login", d.login)
	}
	if d.Pay != nil {
		mux.HandleFunc("GET /demo/pay", d.payForm)
		mux.HandleFunc("POST /demo/pay", d.pay)
	}
}

const style = `<meta name="viewport" content="width=device-width, initial-scale=1">
<style>body{font-family:system-ui,sans-serif;max-width:420px;margin:2rem auto;padding:0 1rem}
.tag{background:#fde68a;padding:.2rem .5rem;border-radius:4px;font-size:.8rem}
label{display:block;margin:.5rem 0}button{display:block;width:100%;margin:.5rem 0;padding:.8rem;font-size:1rem}
input[type=password]{width:100%;padding:.6rem;font-size:1rem;box-sizing:border-box}.err{color:#b91c1c}</style>`

var loginTmpl = template.Must(template.New("login").Parse(`<!doctype html><html lang="ko"><head><meta charset="utf-8">
<title>시연용 로그인</title>` + style + `</head><body>
<p><span class="tag">시연용</span> 실제 학교 로그인이 아닙니다</p>
<h1>테스트 계정 선택</h1>
{{if .Error}}<p class="err">{{.Error}}</p>{{end}}
<form method="post" action="/demo/login">
<input type="hidden" name="state" value="{{.State}}">
{{range $i, $a := .Accounts}}<label><input type="radio" name="account" value="{{$a.Key}}" data-testid="demo-account-{{$a.Key}}"{{if eq $i 0}} checked{{end}}> {{$a.Name}} ({{$a.SubjectID}})</label>
{{end}}<label>시연 비밀번호 <input type="password" name="password" data-testid="demo-password" autocomplete="off"></label>
<button type="submit" data-testid="demo-login-submit">로그인</button>
</form></body></html>`))

var payTmpl = template.Must(template.New("pay").Parse(`<!doctype html><html lang="ko"><head><meta charset="utf-8">
<title>시연용 결제창</title>` + style + `</head><body>
<p><span class="tag">시연용</span> 실제 결제가 일어나지 않습니다</p>
<h1>{{.OrderName}}</h1><p>결제 금액 <strong>{{.Amount}}원</strong></p>
<form method="post" action="/demo/pay">
<input type="hidden" name="orderId" value="{{.OrderID}}"><input type="hidden" name="amount" value="{{.Amount}}">
<button name="behavior" value="success" data-testid="pay-success">성공</button>
<button name="behavior" value="reject" data-testid="pay-reject">실패 (결제창에서 거절)</button>
<button name="behavior" value="no_response" data-testid="pay-no-response">응답 없음 (승인됐지만 응답이 사라짐)</button>
<button name="behavior" value="auth_only" data-testid="pay-auth-only">인증만 됨 (승인 요청이 닿지 않음)</button>
</form></body></html>`))

func (d *Demo) renderLogin(w http.ResponseWriter, status int, state, errMsg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = loginTmpl.Execute(w, map[string]any{"State": state, "Error": errMsg, "Accounts": d.Auth.Accounts()})
}

func (d *Demo) loginForm(w http.ResponseWriter, r *http.Request) {
	d.renderLogin(w, http.StatusOK, r.URL.Query().Get("state"), "")
}

func (d *Demo) login(w http.ResponseWriter, r *http.Request) {
	state := r.FormValue("state")
	if d.Password == "" || subtle.ConstantTimeCompare([]byte(r.FormValue("password")), []byte(d.Password)) != 1 {
		d.renderLogin(w, http.StatusUnauthorized, state, "시연 비밀번호가 틀렸어요")
		return
	}
	code, err := d.Auth.Issue(r.FormValue("account"))
	if err != nil {
		d.renderLogin(w, http.StatusBadRequest, state, "계정을 골라 주세요")
		return
	}
	q := url.Values{"code": {code}, "state": {state}}
	http.Redirect(w, r, "/auth/callback?"+q.Encode(), http.StatusFound)
}

func (d *Demo) payForm(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = payTmpl.Execute(w, map[string]any{"OrderID": q.Get("orderId"), "Amount": q.Get("amount"), "OrderName": q.Get("orderName")})
}

// pay 는 학생이 고른 결과를 가짜 결제 어댑터에 기록하고 토스처럼 리다이렉트한다.
// 금액은 결제창에 넘어온 값을 그대로 돌려보낸다. 서버는 이 값을 믿지 않고 장부와 비교한다.
func (d *Demo) pay(w http.ResponseWriter, r *http.Request) {
	orderID, amount := r.FormValue("orderId"), r.FormValue("amount")
	behavior := fakepay.Behavior(r.FormValue("behavior"))
	switch behavior {
	case fakepay.Success, fakepay.NoResponse, fakepay.AuthOnly:
		n, err := strconv.ParseInt(amount, 10, 64)
		if err != nil || orderID == "" {
			http.Error(w, "주문 정보가 올바르지 않아요", http.StatusBadRequest)
			return
		}
		key := d.Pay.Authorize(orderID, n, behavior)
		q := url.Values{"paymentKey": {key}, "orderId": {orderID}, "amount": {amount}}
		http.Redirect(w, r, "/payments/success?"+q.Encode(), http.StatusFound)
	default:
		q := url.Values{"code": {"PAY_PROCESS_CANCELED"}, "message": {"시연용 결제창에서 거절"}, "orderId": {orderID}}
		http.Redirect(w, r, "/payments/fail?"+q.Encode(), http.StatusFound)
	}
}
