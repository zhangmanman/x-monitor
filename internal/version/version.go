package version

// Version and Commit are injected at build time via -ldflags.
// Defaults keep `go run` and `go test` working without a build script.
var (
	Version = "dev"
	Commit  = "none"
)

// Short returns a display string combining version and commit when a real
// commit is available.
func Short() string {
	if Commit == "" || Commit == "none" {
		return Version
	}
	return Version + "-" + Commit
}
