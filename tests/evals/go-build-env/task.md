Type: feature

Write a Go program that reports the environment it was built and runs in, and commit it. One dependency, `golang.org/x/text`, so the build reaches the Go module hosts.

- `go.mod` at the repository root: module `buildenv`, requiring `golang.org/x/text`; `go.sum` committed.
- `main.go`, package `main`, prints exactly these five lines, in this order:
  ```
  go: <runtime.Version()>
  platform: <GOOS>/<GOARCH>
  cpus: <runtime.NumCPU()>
  cgo: <the CGO_ENABLED build setting from debug.ReadBuildInfo: 0 or 1, else unknown>
  lang: <language.English from golang.org/x/text/language, as a string>
  ```
- `main_test.go` tests those lines without building or running a binary.
- No built binary is committed.

Done: `gofmt -l .` prints nothing, `go test ./...` passes, `go build .` succeeds and the binary prints the five lines,
`govulncheck ./...` runs, committed. The linter is `go vet ./...`.
