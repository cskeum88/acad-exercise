package main

// 의존 규칙 표. 경로는 모듈 경로(campusmobility/) 뒤의 상대 경로이며,
// 접두사는 "경로가 같거나 접두사 + '/' 로 시작"하는 패키지에 모두 적용된다.

const modulePrefix = "campusmobility/"

// 도메인 모듈 8개와 그룹.
const (
	modRental  = "internal/rental"
	modPayment = "internal/payment"
	modUser    = "internal/user"
	modShuttle = "internal/shuttle"
	modQuery   = "internal/query"
	modAdmin   = "internal/admin"
	modAudit   = "internal/audit"
	modRules   = "internal/rules"
)

var (
	coreModules     = []string{modRental, modPayment, modUser} // 핵심 거래
	locationModules = []string{modShuttle, modQuery}           // 위치 정보
	adminModules    = []string{modAdmin}                       // 관리
	commonModules   = []string{modAudit, modRules}             // 공통
	domainModules   = []string{modRental, modPayment, modUser, modShuttle, modQuery, modAdmin, modAudit, modRules}
	realAdapters    = []string{
		"internal/adapter/sso", "internal/adapter/toss", "internal/adapter/postgres",
		"internal/adapter/sysclock", "internal/adapter/rulefile",
	}
)

// ForbidRule 은 "From 에 속한 패키지가 To 에 속한 패키지를 import 하면 위반"인 규칙 한 줄이다.
// ExceptFrom 에 속한 importer 는 허용한다. 같은 To 영역 안의 import 는 검사하지 않는다.
type ForbidRule struct {
	Num        int
	Source     string
	From       []string
	ExceptFrom []string
	To         []string
	Msg        string
}

// forbidRules 는 import 금지 규칙 표다.
var forbidRules = []ForbidRule{
	// 규칙 1 (일부): 도메인 모듈은 어댑터·진입점을 import 하지 않는다. (외부 패키지는 externalAllow 로 검사)
	{Num: 1, Source: "architecture.md 5절 의존 규칙 1", From: domainModules,
		To:  []string{"internal/adapter", "internal/entry"},
		Msg: "도메인 모듈은 포트만 의존해야 하며 어댑터·진입점을 import 할 수 없다"},

	// 규칙 2: 어댑터는 도메인 모듈을 import 하지 않는다.
	{Num: 2, Source: "architecture.md 5절 의존 규칙 2", From: []string{"internal/adapter"},
		To:  domainModules,
		Msg: "어댑터는 도메인 모듈을 import 할 수 없다"},

	// 규칙 3: 결제 → 대여 는 payment.RentalGate 인터페이스로만.
	{Num: 3, Source: "architecture.md 5절 의존 규칙 3", From: []string{modPayment},
		To:  []string{modRental},
		Msg: "결제는 대여를 import 할 수 없다 (payment.RentalGate 인터페이스로만 호출)"},

	// 규칙 5: 관리 모듈 진입은 감사 경계로만.
	{Num: 5, Source: "architecture.md 5절 의존 규칙 5", From: []string{"internal"},
		ExceptFrom: []string{"internal/entry/auditgate"},
		To:         []string{modAdmin},
		Msg:        "관리 모듈은 internal/entry/auditgate 로만 진입할 수 있다"},

	// 규칙 6: 그룹 방향 관리 → 위치 정보 → 핵심 거래.
	{Num: 6, Source: "architecture.md 5절 의존 규칙 6", From: coreModules,
		To:  concat(locationModules, adminModules),
		Msg: "핵심 거래 모듈은 위치 정보·관리 모듈을 import 할 수 없다"},
	{Num: 6, Source: "architecture.md 5절 의존 규칙 6", From: locationModules,
		To:  adminModules,
		Msg: "위치 정보 모듈은 관리 모듈을 import 할 수 없다"},
	{Num: 6, Source: "architecture.md 5절 의존 규칙 6", From: commonModules,
		To:  concat(coreModules, locationModules, adminModules),
		Msg: "공통 모듈은 다른 그룹의 도메인 모듈을 import 할 수 없다"},
	{Num: 6, Source: "architecture.md 5절 의존 규칙 6", From: []string{modShuttle},
		To:  []string{modQuery},
		Msg: "셔틀은 조회를 import 할 수 없다"},

	// 규칙 7: 운영 규칙 파일 포트는 운영 규칙 모듈만 쓴다.
	{Num: 7, Source: "architecture.md 5절 의존 규칙 7", From: []string{"internal"},
		ExceptFrom: []string{modRules, "internal/adapter/rulefile", "internal/adapter/fake/rulesource"},
		To:         []string{"internal/port/rulesource"},
		Msg:        "운영 규칙 파일 포트는 운영 규칙 모듈과 그 어댑터만 사용할 수 있다"},

	// 규칙 8: 시연 진입점은 실제 어댑터를 쓰지 않고, 도메인은 시연 진입점을 모른다.
	{Num: 8, Source: "architecture.md 5절 의존 규칙 8", From: []string{"internal/entry/demo"},
		To:  realAdapters,
		Msg: "시연 진입점은 실제 어댑터를 import 할 수 없다"},
	{Num: 8, Source: "architecture.md 5절 의존 규칙 8", From: domainModules,
		To:  []string{"internal/entry/demo"},
		Msg: "도메인 모듈은 시연 진입점을 import 할 수 없다"},

	// 원칙 4: 조회는 DB·결제·인증 포트를 직접 부르지 않는다 (메모리 목록만).
	{Num: 4 + 100, Source: "implementation-plan.md 5절 (원칙 4)", From: []string{modQuery},
		To:  []string{"internal/port/store", "internal/port/payment", "internal/port/auth"},
		Msg: "조회 모듈은 store·payment·auth 포트를 import 할 수 없다 (원칙 4: 메모리 목록에서만 응답)"},
}

// externalAllow 는 규칙 1 의 외부(표준 라이브러리 밖) 패키지 허용 목록이다.
// 키는 외부 import 경로(하위 패키지 포함), 값은 허용되는 도메인 모듈이다.
var externalAllow = map[string][]string{
	// 운영 규칙 파일 형식 (2026-12-10 결정): 운영 규칙 모듈에만 허용한다.
	"github.com/BurntSushi/toml": {modRules},
}

// 규칙 4: devices 테이블은 대여 모듈만 바꾼다 (implementation-plan.md 5절).
const devicesOwner = modRental

var devicesWritePatterns = []string{
	`(?i)UPDATE\s+devices\b`,
	`(?i)INSERT\s+INTO\s+devices\b`,
	`(?i)DELETE\s+FROM\s+devices\b`,
}

func concat(lists ...[]string) []string {
	var out []string
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}
