// Package rules 는 운영 규칙 모듈이다. 요금과 시간 값은 이 모듈의 현재 값을 쓴다 (원칙 10, AD-M003).
// 규칙 파일은 운영 규칙 포트(rulesource)로만 읽는다 (의존 규칙 7).
//
// 새 규칙은 검사 → DB(rule_versions) 저장 → 적용 순서로만 반영한다 (원칙 11).
// 한 항목이라도 틀리면 파일 전체를 적용하지 않고 마지막 정상 규칙으로 계속 동작한다.
package rules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BurntSushi/toml"

	"campusmobility/internal/port/clock"
	"campusmobility/internal/port/rulesource"
	"campusmobility/internal/port/store"
)

// Time 은 시간 규칙이다. 단위는 분이다.
type Time struct {
	PrepaidMinutes        int `toml:"prepaid_minutes" json:"prepaidMinutes"`
	ExtraUnitMinutes      int `toml:"extra_unit_minutes" json:"extraUnitMinutes"`
	ExtraGraceMinutes     int `toml:"extra_grace_minutes" json:"extraGraceMinutes"`
	PaymentTimeoutMinutes int `toml:"payment_timeout_minutes" json:"paymentTimeoutMinutes"`
	HoldMinutes           int `toml:"hold_minutes" json:"holdMinutes"`
	MaxUseMinutes         int `toml:"max_use_minutes" json:"maxUseMinutes"`
}

// Fee 는 기기 종류별 요금이다. 단위는 원이다.
type Fee struct {
	PrepaidFee int64 `toml:"prepaid_fee" json:"prepaidFee"`
	ExtraFee   int64 `toml:"extra_fee" json:"extraFee"`
}

// License 는 면허 확인 규칙이다.
type License struct {
	RequiredKinds []string `toml:"required_kinds" json:"requiredKinds"`
}

// Privacy 는 개인위치정보 규칙이다 (F22, AD-S005).
type Privacy struct {
	LocationRetentionDays int `toml:"location_retention_days" json:"locationRetentionDays"` // 반납 위치 보관 기간(일)
}

// Rules 는 운영 규칙 전체다. 예약할 때 이 값을 대여에 그대로 복사한다.
type Rules struct {
	Version int            `toml:"-" json:"version"`
	Time    Time           `toml:"time" json:"time"`
	License License        `toml:"license" json:"license"`
	Fees    map[string]Fee `toml:"fees" json:"fees"`
	Privacy Privacy        `toml:"privacy" json:"privacy"`
}

// Current 는 모든 모듈이 현재 규칙을 읽는 약속이다 (implementation-plan.md 3.3).
type Current interface {
	Get() Rules
}

// ReloadInterval 은 규칙 파일을 다시 읽는 간격이다 (implementation-plan.md 3.8: 30초마다).
// 이 패키지는 주기 실행을 하지 않는다. 스케줄러가 이 간격으로 Reload 를 부른다.
const ReloadInterval = 30 * time.Second

// 시스템이 아는 기기 종류. devices.kind 의 CHECK (migrations/0001) 와 같다.
var knownKinds = []string{"kickboard", "ebike"}

// limit 은 허용 범위다. 요금·시간 값이 아니라 검사 한계라서 코드에 둔다.
type limit struct {
	key      string
	min, max int64
	get      func(r Rules) int64
}

// timeLimits 는 3.8절 time 항목의 허용 범위다. max_use_minutes 는 따로 검사한다.
var timeLimits = []limit{
	{"time.prepaid_minutes", 1, 120, func(r Rules) int64 { return int64(r.Time.PrepaidMinutes) }},               // 선결제 시간, 1~120
	{"time.extra_unit_minutes", 1, 60, func(r Rules) int64 { return int64(r.Time.ExtraUnitMinutes) }},           // 추가 요금 단위, 1~60
	{"time.extra_grace_minutes", 0, 30, func(r Rules) int64 { return int64(r.Time.ExtraGraceMinutes) }},         // 추가 요금 유예, 0~30
	{"time.payment_timeout_minutes", 1, 10, func(r Rules) int64 { return int64(r.Time.PaymentTimeoutMinutes) }}, // 결제 제한 시간, 1~10
	{"time.hold_minutes", 1, 30, func(r Rules) int64 { return int64(r.Time.HoldMinutes) }},                      // 예약 유지 시간, 1~30
}

// retentionLimit 은 privacy.location_retention_days 의 허용 범위다 (1일~5년).
var retentionLimit = limit{"privacy.location_retention_days", 1, 1825, func(r Rules) int64 { return int64(r.Privacy.LocationRetentionDays) }}

// maxUseUpper 는 max_use_minutes 의 상한이다. 하한은 prepaid_minutes 보다 커야 한다 (3.8).
const maxUseUpper = 480

// feeLimits 는 3.8절 fees.<종류> 항목의 허용 범위다.
var feeLimits = []struct {
	field    string
	min, max int64
	get      func(f Fee) int64
}{
	{"prepaid_fee", 100, 5000, func(f Fee) int64 { return f.PrepaidFee }}, // 선결제 요금, 100~5000원
	{"extra_fee", 100, 2000, func(f Fee) int64 { return f.ExtraFee }},     // 추가 요금 단위당, 100~2000원
}

func isKnownKind(k string) bool {
	for _, v := range knownKinds {
		if v == k {
			return true
		}
	}
	return false
}

// Parse 는 규칙 파일 내용을 읽고 허용 범위를 검사한다.
// 한 항목이라도 틀리면 파일 전체를 거부하고, 틀린 항목을 모두 한 오류에 모아 돌려준다.
func Parse(content []byte) (Rules, error) {
	var r Rules
	md, err := toml.Decode(string(content), &r)
	if err != nil {
		return Rules{}, fmt.Errorf("규칙 파일 형식 오류: %w", err)
	}
	var problems []string
	if extra := md.Undecoded(); len(extra) > 0 {
		keys := make([]string, 0, len(extra))
		for _, k := range extra {
			keys = append(keys, k.String())
		}
		problems = append(problems, fmt.Sprintf("모르는 항목: %s", strings.Join(keys, ", ")))
	}
	for _, l := range timeLimits {
		if v := l.get(r); v < l.min || v > l.max {
			problems = append(problems, fmt.Sprintf("%s = %d, 허용 범위 %d~%d", l.key, v, l.min, l.max))
		}
	}
	if v := retentionLimit.get(r); v < retentionLimit.min || v > retentionLimit.max {
		problems = append(problems, fmt.Sprintf("%s = %d, 허용 범위 %d~%d일", retentionLimit.key, v, retentionLimit.min, retentionLimit.max))
	}
	if v, p := int64(r.Time.MaxUseMinutes), int64(r.Time.PrepaidMinutes); v <= p || v > maxUseUpper {
		problems = append(problems, fmt.Sprintf("time.max_use_minutes = %d, 허용 범위 prepaid_minutes(%d)보다 크고 %d 이하", v, p, maxUseUpper))
	}
	for _, kind := range knownKinds {
		f, ok := r.Fees[kind]
		if !ok {
			problems = append(problems, fmt.Sprintf("fees.%s 가 없습니다. 모든 기기 종류(%s)의 요금이 필요합니다", kind, strings.Join(knownKinds, ", ")))
			continue
		}
		for _, l := range feeLimits {
			if v := l.get(f); v < l.min || v > l.max {
				problems = append(problems, fmt.Sprintf("fees.%s.%s = %d, 허용 범위 %d~%d원", kind, l.field, v, l.min, l.max))
			}
		}
	}
	var unknownFees []string
	for kind := range r.Fees {
		if !isKnownKind(kind) {
			unknownFees = append(unknownFees, kind)
		}
	}
	sort.Strings(unknownFees)
	for _, kind := range unknownFees {
		problems = append(problems, fmt.Sprintf("fees.%s 는 모르는 기기 종류입니다. 허용: %s", kind, strings.Join(knownKinds, ", ")))
	}
	for _, kind := range r.License.RequiredKinds {
		if !isKnownKind(kind) {
			problems = append(problems, fmt.Sprintf("license.required_kinds 에 모르는 기기 종류 %q 가 있습니다. 허용: %s", kind, strings.Join(knownKinds, ", ")))
		}
	}
	if len(problems) > 0 {
		return Rules{}, errors.New("규칙 파일을 적용할 수 없습니다:\n- " + strings.Join(problems, "\n- "))
	}
	return r, nil
}

// Status 는 관리 화면에 보여 줄 운영 규칙 상태다.
type Status struct {
	Version     int       // 지금 적용 중인 버전 (rule_versions.version)
	AppliedAt   time.Time // 그 버전을 반영한 시각
	LastError   string    // 마지막 파일 읽기가 실패했으면 그 내용, 성공했으면 빈 문자열
	LastErrorAt time.Time // LastError 가 생긴 시각
}

// version 은 rule_versions 한 행이다.
type version struct {
	n         int
	content   []byte
	rules     Rules
	appliedAt time.Time
}

// Module 은 메모리에 현재 규칙을 들고 있다. Get 은 잠금 없이 읽는다.
type Module struct {
	src   rulesource.Source // FromContent 로 만든 모듈은 nil
	db    store.DB
	clock clock.Clock
	cur   atomic.Pointer[Rules]

	mu      sync.Mutex // Reload 와 Status 가 쓰는 아래 값을 지킨다
	content []byte     // 적용 중인 버전의 파일 원문
	applied time.Time
	lastErr string
	errAt   time.Time
}

var _ Current = (*Module)(nil)

// FromContent 는 DB 없이 규칙 내용만으로 모듈을 만든다 (다른 모듈의 단위 테스트용). 버전은 1이고 Reload 는 지원하지 않는다.
func FromContent(content []byte) (*Module, error) {
	r, err := Parse(content)
	if err != nil {
		return nil, err
	}
	r.Version = 1
	m := &Module{content: append([]byte(nil), content...)}
	m.cur.Store(&r)
	return m, nil
}

// Open 은 시작할 때 모듈을 만든다. 저장된 마지막 정상 규칙과 규칙 파일을 함께 본다.
//   - 파일이 통과하고 저장본과 다르면 새 버전으로 저장한 뒤 적용한다.
//   - 파일이 통과하고 저장본과 같으면 저장된 버전을 그대로 적용한다.
//   - 파일이 틀렸거나 읽을 수 없으면 오류를 기록하고 저장된 마지막 정상 규칙으로 동작한다.
//   - 정상 파일도 저장본도 없으면 오류를 돌려준다 (서버는 시작하지 않는다).
func Open(ctx context.Context, src rulesource.Source, db store.DB, c clock.Clock) (*Module, error) {
	m := &Module{src: src, db: db, clock: c}
	m.mu.Lock()
	defer m.mu.Unlock()

	last, err := latest(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("저장된 운영 규칙을 읽을 수 없습니다: %w", err)
	}
	content, fileRules, fileErr := m.readFile(ctx)
	if fileErr != nil {
		if last == nil {
			return nil, fmt.Errorf("정상 규칙 파일도 저장된 규칙도 없어 시작할 수 없습니다: %w", fileErr)
		}
		slog.Error("운영 규칙 파일을 적용하지 못해 저장된 마지막 정상 규칙으로 시작합니다", "version", last.n, "error", fileErr)
		m.setErr(fileErr)
		m.adopt(*last)
		return m, nil
	}
	if last != nil && bytes.Equal(last.content, content) {
		m.adopt(*last)
		return m, nil
	}
	v, err := m.save(ctx, content, fileRules)
	if err != nil {
		return nil, fmt.Errorf("운영 규칙을 저장할 수 없습니다: %w", err)
	}
	m.adopt(v)
	return m, nil
}

// Reload 는 규칙 파일을 다시 읽어 바뀌었으면 적용한다. ReloadInterval 마다 스케줄러가 부른다.
// 파일이 틀렸으면 현재 규칙을 그대로 두고 오류를 기록한 뒤 돌려준다.
// 통과하면 rule_versions 에 먼저 저장하고, 저장에 성공했을 때만 메모리 규칙을 바꾼다 (원칙 11).
func (m *Module) Reload(ctx context.Context) error {
	if m.src == nil || m.db == nil {
		return errors.New("DB 없이 만든 운영 규칙 모듈은 다시 읽을 수 없습니다")
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	content, fileRules, err := m.readFile(ctx)
	if err != nil {
		slog.Error("운영 규칙 파일을 적용하지 못했습니다. 기존 규칙을 유지합니다", "version", m.cur.Load().Version, "error", err)
		m.setErr(err)
		return err
	}
	m.lastErr = ""
	m.errAt = time.Time{}
	if bytes.Equal(content, m.content) {
		return nil
	}
	v, err := m.save(ctx, content, fileRules)
	if err != nil {
		return fmt.Errorf("운영 규칙을 저장할 수 없습니다: %w", err)
	}
	m.adopt(v)
	return nil
}

// Status 는 현재 버전과 마지막 파일 오류를 돌려준다.
func (m *Module) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Status{Version: m.cur.Load().Version, AppliedAt: m.applied, LastError: m.lastErr, LastErrorAt: m.errAt}
}

// Get 은 현재 규칙을 돌려준다. 메모리 값이라 빠르다.
func (m *Module) Get() Rules { return *m.cur.Load() }

// readFile 은 파일을 읽고 검사한다. 호출하는 쪽이 mu 를 쥐고 있어야 한다.
func (m *Module) readFile(ctx context.Context) ([]byte, Rules, error) {
	content, _, err := m.src.Read(ctx)
	if err != nil {
		return nil, Rules{}, fmt.Errorf("운영 규칙 파일을 읽을 수 없습니다: %w", err)
	}
	r, err := Parse(content)
	if err != nil {
		return nil, Rules{}, err
	}
	return content, r, nil
}

func (m *Module) setErr(err error) {
	m.lastErr = err.Error()
	m.errAt = m.clock.Now()
}

// adopt 는 저장된 버전을 메모리에 적용한다. mu 를 쥐고 부른다.
func (m *Module) adopt(v version) {
	r := v.rules
	r.Version = v.n
	m.cur.Store(&r)
	m.content = v.content
	m.applied = v.appliedAt
}

// save 는 통과한 규칙을 새 버전으로 저장한다. 같은 내용이 이미 마지막 버전이면 그것을 돌려주고,
// 다른 서버가 같은 번호를 먼저 저장해 고유 제약에 걸리면 DB 의 마지막 버전을 다시 읽어 돌려준다.
func (m *Module) save(ctx context.Context, content []byte, parsed Rules) (version, error) {
	var out version
	err := m.db.InTx(ctx, func(tx store.Tx) error {
		last, err := latest(ctx, tx)
		if err != nil {
			return err
		}
		if last != nil && bytes.Equal(last.content, content) {
			out = *last
			return nil
		}
		n := 1
		if last != nil {
			n = last.n + 1
		}
		parsed.Version = n
		js, err := json.Marshal(parsed)
		if err != nil {
			return err
		}
		now := m.clock.Now()
		if _, err := tx.Exec(ctx,
			`INSERT INTO rule_versions (version, content, rules, applied_at) VALUES ($1, $2, $3, $4)`,
			n, string(content), js, now); err != nil {
			return err
		}
		out = version{n: n, content: append([]byte(nil), content...), rules: parsed, appliedAt: now}
		return nil
	})
	if errors.Is(err, store.ErrUniqueViolation) {
		// 다른 서버가 먼저 저장했다. DB 의 마지막 버전을 따른다.
		last, err := latest(ctx, m.db)
		if err != nil {
			return version{}, err
		}
		if last == nil {
			return version{}, errors.New("규칙 버전 저장이 충돌했는데 저장된 버전이 없습니다")
		}
		return *last, nil
	}
	return out, err
}

// latest 는 rule_versions 의 마지막 행을 읽는다. 없으면 nil 이다.
func latest(ctx context.Context, q store.Tx) (*version, error) {
	var v version
	var js []byte
	var content string
	found, err := store.One(ctx, q,
		`SELECT version, content, rules, applied_at FROM rule_versions ORDER BY version DESC LIMIT 1`,
		nil, &v.n, &content, &js, &v.appliedAt)
	if err != nil || !found {
		return nil, err
	}
	v.content = []byte(content)
	if err := json.Unmarshal(js, &v.rules); err != nil {
		return nil, fmt.Errorf("저장된 규칙 해석 실패(version %d): %w", v.n, err)
	}
	v.rules.Version = v.n
	return &v, nil
}
