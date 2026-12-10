// archcheck 는 import 관계를 의존 규칙(architecture.md 5절)과 대조한다.
// 사용: 저장소 루트에서 go run ./tools/archcheck
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Pkg 는 go list -json 결과 중 검사에 필요한 부분이다.
type Pkg struct {
	ImportPath string
	Dir        string
	GoFiles    []string
	Imports    []string
}

func main() {
	pkgs, err := loadPackages()
	if err != nil {
		fmt.Fprintln(os.Stderr, "go list 실패:", err)
		os.Exit(2)
	}
	violations := Check(pkgs, os.ReadFile)
	for _, v := range violations {
		fmt.Println(v)
	}
	if len(violations) > 0 {
		fmt.Printf("위반 %d건\n", len(violations))
		os.Exit(1)
	}
	fmt.Println("위반 0건")
}

// loadPackages 는 node_modules 를 피하려고 ./internal/... ./cmd/... 만 조회한다.
func loadPackages() ([]Pkg, error) {
	cmd := exec.Command("go", "list", "-json", "./internal/...", "./cmd/...")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(strings.NewReader(string(out)))
	var pkgs []Pkg
	for {
		var p Pkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

// rel 은 모듈 경로 접두사를 뗀 상대 경로를 돌려준다. 모듈 밖이면 ok=false.
func rel(importPath string) (string, bool) {
	if strings.HasPrefix(importPath, modulePrefix) {
		return strings.TrimPrefix(importPath, modulePrefix), true
	}
	return importPath, false
}

// under 는 p 가 prefix 와 같거나 그 아래인지 본다.
func under(p, prefix string) bool {
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

func underAny(p string, prefixes []string) bool {
	for _, x := range prefixes {
		if under(p, x) {
			return true
		}
	}
	return false
}

func isStdlib(importPath string) bool {
	first, _, _ := strings.Cut(importPath, "/")
	return !strings.Contains(first, ".")
}

// moduleOf 는 패키지가 속한 도메인 모듈을 돌려준다. 없으면 "".
func moduleOf(p string) string {
	for _, m := range domainModules {
		if under(p, m) {
			return m
		}
	}
	return ""
}

func externalAllowed(imp, module string) bool {
	for path, mods := range externalAllow {
		if under(imp, path) {
			for _, m := range mods {
				if m == module {
					return true
				}
			}
		}
	}
	return false
}

// Check 는 메모리의 패키지 목록을 모든 규칙과 대조해 위반 줄을 정렬해 돌려준다.
// readFile 은 규칙 4 의 소스 읽기용이며 테스트에서 바꿔 끼운다.
func Check(pkgs []Pkg, readFile func(string) ([]byte, error)) []string {
	var out []string
	for _, p := range pkgs {
		from, ok := rel(p.ImportPath)
		if !ok || under(from, "cmd") { // cmd 는 조립 지점이라 모든 규칙에서 제외
			continue
		}
		out = append(out, checkImports(p, from)...)
		out = append(out, checkDevicesSQL(p, from, readFile)...)
	}
	sort.Strings(out)
	return out
}

func checkImports(p Pkg, from string) []string {
	var out []string
	for _, imp := range p.Imports {
		to, internal := rel(imp)
		if !internal {
			// 규칙 1: 표준 라이브러리 밖 외부 패키지 (architecture.md 5절 의존 규칙 1)
			if m := moduleOf(from); m != "" && !isStdlib(imp) && !externalAllowed(imp, m) {
				out = append(out, fmt.Sprintf("[규칙 1] %s → %s: 도메인 모듈은 허용 목록 밖의 외부 패키지를 import 할 수 없다", p.ImportPath, imp))
			}
			continue
		}
		for _, r := range forbidRules {
			if !underAny(from, r.From) || underAny(from, r.ExceptFrom) || !underAny(to, r.To) {
				continue
			}
			if underAny(from, r.To) && moduleOf(from) != "" && moduleOf(from) == moduleOf(to) {
				continue // 같은 모듈 안 import
			}
			num := r.Num
			if num > 100 {
				num -= 100
			}
			label := fmt.Sprintf("규칙 %d", num)
			if r.Num > 100 {
				label = "원칙 4"
			}
			out = append(out, fmt.Sprintf("[%s] %s → %s: %s", label, p.ImportPath, imp, r.Msg))
		}
	}
	return out
}

var devicesRegexps = compilePatterns(devicesWritePatterns)

func compilePatterns(ps []string) []*regexp.Regexp {
	var res []*regexp.Regexp
	for _, s := range ps {
		res = append(res, regexp.MustCompile(s))
	}
	return res
}

// checkDevicesSQL 은 규칙 4: 대여 모듈 밖에서 devices 테이블을 바꾸는 SQL 문자열을 찾는다.
func checkDevicesSQL(p Pkg, from string, readFile func(string) ([]byte, error)) []string {
	if under(from, devicesOwner) {
		return nil
	}
	var out []string
	for _, f := range p.GoFiles {
		path := filepath.Join(p.Dir, f)
		data, err := readFile(path)
		if err != nil {
			out = append(out, fmt.Sprintf("[규칙 4] %s:0: 파일을 읽지 못했다: %v", path, err))
			continue
		}
		src := string(data)
		for _, re := range devicesRegexps {
			for _, loc := range re.FindAllStringIndex(src, -1) {
				line := 1 + strings.Count(src[:loc[0]], "\n")
				out = append(out, fmt.Sprintf("[규칙 4] %s:%d: devices 테이블은 internal/rental 만 바꿀 수 있다 (%q)",
					path, line, strings.Join(strings.Fields(src[loc[0]:loc[1]]), " ")))
			}
		}
	}
	return out
}
