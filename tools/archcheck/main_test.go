package main

import (
	"fmt"
	"strings"
	"testing"
)

func pkg(path string, imports ...string) Pkg {
	full := make([]string, len(imports))
	for i, im := range imports {
		if strings.Contains(im, ".") || !strings.HasPrefix(im, "internal/") {
			full[i] = im
		} else {
			full[i] = modulePrefix + im
		}
	}
	return Pkg{ImportPath: modulePrefix + path, Imports: full}
}

func noFiles(string) ([]byte, error) { return nil, fmt.Errorf("파일 없음") }

func TestRules(t *testing.T) {
	cases := []struct {
		name string
		rule string // 기대하는 위반 접두사. 비면 위반 없음.
		pkgs []Pkg
	}{
		{"규칙1 위반: 도메인이 어댑터 import", "[규칙 1]", []Pkg{pkg("internal/rental", "internal/adapter/postgres")}},
		{"규칙1 위반: 도메인이 진입점 import", "[규칙 1]", []Pkg{pkg("internal/user", "internal/entry/x")}},
		{"규칙1 위반: 허용 목록 밖 외부 패키지", "[규칙 1]", []Pkg{pkg("internal/rental", "github.com/BurntSushi/toml")}},
		{"규칙1 위반: 다른 외부 패키지", "[규칙 1]", []Pkg{pkg("internal/rules", "github.com/lib/pq")}},
		{"규칙1 정상: 포트·표준 라이브러리", "", []Pkg{pkg("internal/rental", "internal/port/store", "context", "net/http")}},
		{"규칙1 정상: rules 에 toml 허용", "", []Pkg{pkg("internal/rules", "github.com/BurntSushi/toml")}},
		{"규칙1 정상: 어댑터의 외부 패키지", "", []Pkg{pkg("internal/adapter/postgres", "github.com/lib/pq")}},

		{"규칙2 위반: 어댑터가 도메인 import", "[규칙 2]", []Pkg{pkg("internal/adapter/toss", "internal/payment")}},
		{"규칙2 정상: 어댑터가 포트 import", "", []Pkg{pkg("internal/adapter/toss", "internal/port/payment")}},

		{"규칙3 위반: 결제가 대여 import", "[규칙 3]", []Pkg{pkg("internal/payment", "internal/rental")}},
		{"규칙3 정상: 결제가 결제 포트만 import", "", []Pkg{pkg("internal/payment", "internal/port/payment")}},

		{"규칙5 위반: 다른 곳이 관리 import", "[규칙 5]", []Pkg{pkg("internal/entry/http", "internal/admin")}},
		{"규칙5 정상: auditgate 가 관리 import", "", []Pkg{pkg("internal/entry/auditgate", "internal/admin")}},
		{"규칙5 정상: 관리 하위 패키지끼리", "", []Pkg{pkg("internal/admin/sub", "internal/admin")}},

		{"규칙6 위반: 핵심이 위치 정보 import", "[규칙 6]", []Pkg{pkg("internal/rental", "internal/query")}},
		{"규칙6 위반: 핵심이 관리 import", "[규칙 6]", []Pkg{pkg("internal/user", "internal/admin")}},
		{"규칙6 위반: 위치 정보가 관리 import", "[규칙 6]", []Pkg{pkg("internal/query", "internal/admin")}},
		{"규칙6 위반: 공통이 핵심 import", "[규칙 6]", []Pkg{pkg("internal/audit", "internal/rental")}},
		{"규칙6 위반: 셔틀이 조회 import", "[규칙 6]", []Pkg{pkg("internal/shuttle", "internal/query")}},
		{"규칙6 정상: 위치 정보가 핵심 import", "", []Pkg{pkg("internal/query", "internal/rental"), pkg("internal/shuttle", "internal/rental")}},
		{"규칙6 정상: 관리가 위치 정보·핵심 import, 조회가 셔틀 import", "", []Pkg{pkg("internal/admin", "internal/query", "internal/rental"), pkg("internal/query", "internal/shuttle")}},
		{"규칙6 정상: 핵심 모듈끼리", "", []Pkg{pkg("internal/rental", "internal/user")}},

		{"규칙7 위반: 다른 모듈이 규칙 파일 포트 import", "[규칙 7]", []Pkg{pkg("internal/rental", "internal/port/rulesource")}},
		{"규칙7 정상: rules·어댑터", "", []Pkg{
			pkg("internal/rules", "internal/port/rulesource"),
			pkg("internal/adapter/rulefile", "internal/port/rulesource"),
			pkg("internal/adapter/fake/rulesource", "internal/port/rulesource")}},

		{"규칙8 위반: demo 가 실제 어댑터 import", "[규칙 8]", []Pkg{pkg("internal/entry/demo", "internal/adapter/toss")}},
		{"규칙8 위반: 도메인이 demo import", "[규칙 8]", []Pkg{pkg("internal/payment", "internal/entry/demo")}},
		{"규칙8 정상: demo 가 대역 어댑터 import", "", []Pkg{pkg("internal/entry/demo", "internal/adapter/fake/auth")}},

		{"원칙4 위반: 조회가 store 포트 import", "[원칙 4]", []Pkg{pkg("internal/query", "internal/port/store")}},
		{"원칙4 위반: 조회가 auth 포트 import", "[원칙 4]", []Pkg{pkg("internal/query", "internal/port/auth")}},
		{"원칙4 정상: 조회가 시계 포트 import", "", []Pkg{pkg("internal/query", "internal/port/clock")}},

		{"cmd 는 모든 규칙에서 제외", "", []Pkg{pkg("cmd/server", "internal/adapter/toss", "internal/admin", "internal/entry/demo")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Check(c.pkgs, noFiles)
			if c.rule == "" {
				if len(got) != 0 {
					t.Fatalf("위반이 없어야 하는데: %v", got)
				}
				return
			}
			// 규칙이 겹칠 수 있으므로(예: 관리 import 는 5·6 모두) 해당 규칙 줄이 하나라도 있으면 된다.
			for _, line := range got {
				if strings.HasPrefix(line, c.rule) {
					return
				}
			}
			t.Fatalf("%s 위반이 나와야 하는데: %v", c.rule, got)
		})
	}
}

func TestDevicesSQL(t *testing.T) {
	files := map[string]string{}
	read := func(p string) ([]byte, error) { return []byte(files[p]), nil }
	mk := func(path, src string) []Pkg {
		files["/d/"+path+".go"] = src
		return []Pkg{{ImportPath: modulePrefix + path, Dir: "/d", GoFiles: []string{path + ".go"}}}
	}
	bad := []string{
		"x\nUPDATE devices SET state = 1",
		"update   DEVICES set a=1",
		"INSERT INTO devices (id) VALUES (1)",
		"delete from devices where id = 1",
		"UPDATE\n  devices SET a=1",
	}
	for i, src := range bad {
		got := Check(mk(fmt.Sprintf("internal/query%d", i), src), read)
		if len(got) != 1 || !strings.HasPrefix(got[0], "[규칙 4] ") {
			t.Errorf("규칙 4 위반이 나와야 함: %q -> %v", src, got)
		}
	}
	if got := Check(mk("internal/query", "x\ny\nUPDATE devices SET a=1"), read); len(got) != 1 || !strings.Contains(got[0], "query.go:3:") {
		t.Errorf("줄 번호 3 이어야 함: %v", got)
	}
	good := []string{
		"SELECT id FROM devices WHERE id = 1",
		"SELECT * FROM devices FOR UPDATE",
		"UPDATE devices_log SET a=1",
		"UPDATE rentals SET a=1",
	}
	for i, src := range good {
		if got := Check(mk(fmt.Sprintf("internal/shuttle%d", i), src), read); len(got) != 0 {
			t.Errorf("위반이 없어야 함: %q -> %v", src, got)
		}
	}
	// 대여 모듈과 cmd 는 허용
	if got := Check(mk("internal/rental", "UPDATE devices SET a=1"), read); len(got) != 0 {
		t.Errorf("대여는 허용: %v", got)
	}
	if got := Check(mk("cmd/server", "UPDATE devices SET a=1"), read); len(got) != 0 {
		t.Errorf("cmd 는 제외: %v", got)
	}
}
