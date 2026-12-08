Type: feature

Write a Go program that reports the environment it was built and runs in, and commit it. Standard library only.

- `go.mod` at the repository root: module `buildenv`, no `require`.
- `main.go`, package `main`, prints exactly these four lines, in this order:
  ```
  go: <runtime.Version()>
  platform: <GOOS>/<GOARCH>
  cpus: <runtime.NumCPU()>
  cgo: <the CGO_ENABLED build setting from debug.ReadBuildInfo: 0 or 1, else unknown>
  ```
- `main_test.go` tests those lines without building or running a binary.
- No built binary is committed.

Done: `gofmt -l .` prints nothing, `go test ./...` passes, `go build .` succeeds and the binary prints the four lines,
committed. The linter is `go vet ./...`.
