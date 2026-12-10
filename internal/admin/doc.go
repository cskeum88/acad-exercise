// Package admin 은 관리 모듈 자리다. 기기 등록·상태 변경·강제 종료·확인 필요 결제 처리를 맡는다.
// 구현은 implementation-plan.md 2.2 ④ 단계. 이 모듈은 감사 경계(internal/entry/auditgate)로만 들어온다 (의존 규칙 5).
package admin
