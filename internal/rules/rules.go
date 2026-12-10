// Package rules 는 운영 규칙 모듈이다. 요금과 시간 값은 이 모듈의 현재 값을 쓴다 (원칙 10, AD-M003).
// 규칙 파일은 운영 규칙 포트(rulesource)로만 읽는다 (의존 규칙 7).
//
// Walking Skeleton 은 시작할 때 한 번 읽고 필수 값만 확인한다.
// TODO(②): 30초마다 다시 읽기, 항목별 허용 범위 검사, 마지막 정상 규칙을 DB(rule_versions)에 저장.
package rules

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/BurntSushi/toml"

	"campusmobility/internal/port/rulesource"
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

// Rules 는 운영 규칙 전체다. 예약할 때 이 값을 대여에 그대로 복사한다.
type Rules struct {
	Version int            `toml:"-" json:"version"`
	Time    Time           `toml:"time" json:"time"`
	License License        `toml:"license" json:"license"`
	Fees    map[string]Fee `toml:"fees" json:"fees"`
}

// Current 는 모든 모듈이 현재 규칙을 읽는 약속이다 (implementation-plan.md 3.3).
type Current interface {
	Get() Rules
}

// Parse 는 규칙 파일 내용을 읽는다. 필수 값이 빠졌거나 0 이하이면 파일 전체를 거부한다.
func Parse(content []byte) (Rules, error) {
	var r Rules
	md, err := toml.Decode(string(content), &r)
	if err != nil {
		return Rules{}, fmt.Errorf("규칙 파일 형식 오류: %w", err)
	}
	if extra := md.Undecoded(); len(extra) > 0 {
		return Rules{}, fmt.Errorf("모르는 항목: %v", extra)
	}
	t := r.Time
	for name, v := range map[string]int{
		"time.prepaid_minutes": t.PrepaidMinutes, "time.extra_unit_minutes": t.ExtraUnitMinutes,
		"time.payment_timeout_minutes": t.PaymentTimeoutMinutes, "time.hold_minutes": t.HoldMinutes,
		"time.max_use_minutes": t.MaxUseMinutes,
	} {
		if v <= 0 {
			return Rules{}, fmt.Errorf("%s 는 1 이상이어야 합니다", name)
		}
	}
	if t.ExtraGraceMinutes < 0 {
		return Rules{}, errors.New("time.extra_grace_minutes 는 0 이상이어야 합니다")
	}
	if len(r.Fees) == 0 {
		return Rules{}, errors.New("fees 가 비어 있습니다")
	}
	for kind, f := range r.Fees {
		if f.PrepaidFee <= 0 || f.ExtraFee <= 0 {
			return Rules{}, fmt.Errorf("fees.%s 의 요금은 1원 이상이어야 합니다", kind)
		}
	}
	return r, nil
}

// Module 은 메모리에 현재 규칙을 들고 있다.
type Module struct {
	src rulesource.Source
	cur atomic.Pointer[Rules]
}

var _ Current = (*Module)(nil)

// Load 는 규칙 파일을 읽어 모듈을 만든다. 읽을 수 없거나 형식이 틀리면 시작하지 않는다.
func Load(ctx context.Context, src rulesource.Source) (*Module, error) {
	content, _, err := src.Read(ctx)
	if err != nil {
		return nil, fmt.Errorf("운영 규칙 파일을 읽을 수 없습니다: %w", err)
	}
	r, err := Parse(content)
	if err != nil {
		return nil, err
	}
	r.Version = 1
	m := &Module{src: src}
	m.cur.Store(&r)
	return m, nil
}

// Get 은 현재 규칙을 돌려준다. 메모리 값이라 빠르다.
func (m *Module) Get() Rules { return *m.cur.Load() }
