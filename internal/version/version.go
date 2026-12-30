package version

import "fmt"

var (
	Version       = "0.1.0-dev"
	Commit        = "none"
	Date          = "unknown"
	EngineVersion = "1.98.8"
)

func Full() string {
	return fmt.Sprintf("%s (%s · %s)", Version, Commit, Date)
}
