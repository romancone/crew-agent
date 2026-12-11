set -euo pipefail
f() { echo "FAIL: $*"; exit 1; }
[[ -f go.mod && -f go.sum && -f main.go && -f main_test.go ]] || f "go.mod, go.sum, main.go or main_test.go missing"
go mod edit -json | jq -e '.Require // [] | any(.Path == "golang.org/x/text")' >/dev/null || f "go.mod does not require golang.org/x/text"
go mod download || f "go mod download failed — proxy.golang.org, sum.golang.org or storage.googleapis.com closed? sbx policy log"
[[ -z "$(gofmt -l .)" ]] || f "gofmt: $(gofmt -l . | tr '\n' ' ')"
go vet ./...
go test ./...
go build -o /tmp/buildenv .
out="$(/tmp/buildenv)"
printf '%s\n' "${out}"
want="go: $(go env GOVERSION)
platform: $(go env GOOS)/$(go env GOARCH)
cpus: $(nproc)"
[[ "$(head -3 <<<"${out}")" == "${want}" ]] || f "the first three lines are not: ${want}"
[[ "$(sed -n 4p <<<"${out}")" =~ ^cgo:\ (0|1|unknown)$ ]] || f "line 4 is not 'cgo: 0|1|unknown'"
[[ "$(sed -n 5p <<<"${out}")" == "lang: en" ]] || f "line 5 is not 'lang: en'"
[[ "$(wc -l <<<"${out}")" -eq 5 ]] || f "not exactly five lines"
command -v govulncheck >/dev/null || f "govulncheck is not on PATH in the image"
rc=0; govulncheck ./... >/tmp/govulncheck.out 2>&1 || rc=$?
[[ ${rc} -eq 0 || ${rc} -eq 3 ]] || f "govulncheck exited ${rc} — vuln.go.dev closed? $(tail -1 /tmp/govulncheck.out)"
echo "built and ran: $(go env GOVERSION) $(go env GOOS)/$(go env GOARCH)"
