set -euo pipefail
f() { echo "FAIL: $*"; exit 1; }
[[ -f go.mod && -f main.go && -f main_test.go ]] || f "go.mod, main.go or main_test.go missing"
if grep -q '^require' go.mod; then f "go.mod has a require"; fi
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
[[ "$(wc -l <<<"${out}")" -eq 4 ]] || f "not exactly four lines"
echo "built and ran: $(go env GOVERSION) $(go env GOOS)/$(go env GOARCH)"
