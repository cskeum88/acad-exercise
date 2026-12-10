// Package app 은 모든 모듈과 어댑터를 조립한다. 조립하는 곳이라 의존 규칙 검사에서 뺀다 (implementation-plan.md 5절).
package app

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
)

// Config 는 실행 설정이다 (implementation-plan.md 3.9).
type Config struct {
	Mode           string // dev, demo, prod
	AuthAdapter    string // fake, sso
	PaymentAdapter string // fake, toss
	DemoPassword   string
	DatabaseURL    string
	RulesDir       string
	TossClientKey  string
	TossSecretKey  string
	PublicBaseURL  string
	DemoShuttleKey string // 시연용 셔틀 단말 키 (개발·시연 모드에서만)
	PollSeconds    int
	SessionSecret  []byte
	HTTPAddr       string
}

// ConfigFromEnv 는 환경 변수에서 설정을 읽고 확인한다.
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	c := Config{
		Mode: getenv("APP_MODE"), AuthAdapter: getenv("AUTH_ADAPTER"), PaymentAdapter: getenv("PAYMENT_ADAPTER"),
		DemoPassword: getenv("DEMO_PASSWORD"), DatabaseURL: getenv("DATABASE_URL"), RulesDir: getenv("RULES_DIR"),
		TossClientKey: getenv("TOSS_CLIENT_KEY"), TossSecretKey: getenv("TOSS_SECRET_KEY"),
		PublicBaseURL: getenv("PUBLIC_BASE_URL"), SessionSecret: []byte(getenv("SESSION_SECRET")), HTTPAddr: getenv("HTTP_ADDR"),
		DemoShuttleKey: getenv("DEMO_SHUTTLE_KEY"),
	}
	if c.Mode == "" {
		c.Mode = "dev"
	}
	if c.Mode != "prod" {
		if c.AuthAdapter == "" {
			c.AuthAdapter = "fake"
		}
		if c.PaymentAdapter == "" {
			c.PaymentAdapter = "fake"
		}
	}
	if c.RulesDir == "" {
		c.RulesDir = "rules"
	}
	if c.HTTPAddr == "" {
		c.HTTPAddr = ":8080"
	}
	c.PollSeconds = 5
	if v := getenv("POLL_SECONDS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return Config{}, fmt.Errorf("POLL_SECONDS: %w", err)
		}
		c.PollSeconds = n
	}
	if len(c.SessionSecret) == 0 && c.Mode != "prod" {
		c.SessionSecret = make([]byte, 32)
		_, _ = rand.Read(c.SessionSecret)
		slog.Warn("SESSION_SECRET 이 없어 임시 값을 씁니다. 서버를 다시 시작하면 다시 로그인해야 합니다")
	}
	return c, c.Validate()
}

// Validate 는 설정을 확인한다. 실서비스 모드에서 대역이 하나라도 켜져 있으면 시작하지 않는다 (원칙 16, R006).
func (c Config) Validate() error {
	switch c.Mode {
	case "dev", "demo", "prod":
	default:
		return fmt.Errorf("APP_MODE 는 dev, demo, prod 중 하나여야 합니다: %q", c.Mode)
	}
	if c.Mode == "prod" && (c.AuthAdapter == "fake" || c.PaymentAdapter == "fake") {
		return errors.New("실서비스 모드(APP_MODE=prod)에서는 대역 어댑터(가짜 로그인·가짜 결제)를 켤 수 없습니다")
	}
	if c.Mode == "prod" && c.DemoShuttleKey != "" {
		return errors.New("실서비스 모드(APP_MODE=prod)에서는 시연용 셔틀 단말(DEMO_SHUTTLE_KEY)을 쓸 수 없습니다. 단말은 shuttlectl 로 등록하세요")
	}
	switch c.AuthAdapter {
	case "fake":
		if c.DemoPassword == "" {
			return errors.New("가짜 로그인을 쓰려면 DEMO_PASSWORD 가 필요합니다")
		}
	case "sso":
		return errors.New("AUTH_ADAPTER=sso 는 아직 구현되지 않았습니다 (⑤ 단계)")
	default:
		return fmt.Errorf("AUTH_ADAPTER 는 fake 또는 sso 여야 합니다: %q", c.AuthAdapter)
	}
	switch c.PaymentAdapter {
	case "fake":
	case "toss":
		if c.TossClientKey == "" || c.TossSecretKey == "" {
			return errors.New("토스 결제를 쓰려면 TOSS_CLIENT_KEY 와 TOSS_SECRET_KEY 가 필요합니다")
		}
	default:
		return fmt.Errorf("PAYMENT_ADAPTER 는 fake 또는 toss 여야 합니다: %q", c.PaymentAdapter)
	}
	if c.DatabaseURL == "" {
		return errors.New("DATABASE_URL 이 필요합니다")
	}
	if c.PollSeconds < 1 || c.PollSeconds > 7 {
		return fmt.Errorf("POLL_SECONDS 는 1~7 이어야 합니다: %d", c.PollSeconds)
	}
	if len(c.SessionSecret) < 32 {
		return errors.New("SESSION_SECRET 은 32바이트 이상이어야 합니다")
	}
	return nil
}
