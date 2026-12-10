package rental

import (
	"encoding/json"
	"time"

	"campusmobility/internal/rules"
)

// 요금 계산은 대여 모듈의 이 파일에만 둔다 (AD-I004). 값은 코드에 적지 않고,
// 진행 중인 대여는 예약 때 복사한 규칙(rules_snapshot)으로 계산한다 (원칙 10).

// usedMinutes 는 이용 시간을 분 단위로 버림한 값이다. 학생에게 보여 주는 분과 요금 계산의 분을 같게 둔다.
func usedMinutes(startedAt, endedAt time.Time) int {
	if endedAt.Before(startedAt) {
		return 0
	}
	return int(endedAt.Sub(startedAt) / time.Minute)
}

// ExtraUnits 는 추가 요금 횟수다. 이용 시간이 선결제 시간 + 유예 이하면 0이다. 넘으면 선결제 시간을 넘은 시간을
// 추가 요금 단위로 올림한다. 최대 이용 시간까지의 횟수가 상한이다.
// 시작값(30분, 10분 단위, 유예 5분, 최대 120분)이면 35분 0회, 36분 1회, 41분 2회, 2시간 9회, 3시간 9회다.
func ExtraUnits(t rules.Time, minutes int) int {
	if t.ExtraUnitMinutes <= 0 || minutes <= t.PrepaidMinutes+t.ExtraGraceMinutes {
		return 0
	}
	units := ceilDiv(minutes-t.PrepaidMinutes, t.ExtraUnitMinutes)
	return min(units, ceilDiv(t.MaxUseMinutes-t.PrepaidMinutes, t.ExtraUnitMinutes))
}

// ExtraAmount 는 추가 요금(원)이다. 횟수에 그 종류의 단위당 추가 요금을 곱한다.
func ExtraAmount(r rules.Rules, kind string, minutes int) int64 {
	return int64(ExtraUnits(r.Time, minutes)) * r.Fees[kind].ExtraFee
}

func ceilDiv(a, b int) int {
	if a <= 0 {
		return 0
	}
	return (a + b - 1) / b
}

// snapshotRules 는 예약 때 복사한 규칙을 읽는다.
func snapshotRules(raw []byte) (rules.Rules, error) {
	var r rules.Rules
	err := json.Unmarshal(raw, &r)
	return r, err
}
