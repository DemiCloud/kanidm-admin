package app

import (
	"slices"
	"strings"
)

// testedReleases are the Kanidm releases "make compat" covers; a test keeps
// them in step with the Makefile.
var testedReleases = []string{"1.8", "1.9", "1.10", "1.11", "1.12"}

const untestedText = "Untested server version"

// untested reports a server version outside the tested releases. An unknown
// version is not reported.
func untested(ver string) bool {
	major, rest, ok := strings.Cut(ver, ".")
	if !ok {
		return false
	}
	minor, _, _ := strings.Cut(rest, ".")
	minor, _, _ = strings.Cut(minor, "-")
	return !slices.Contains(testedReleases, major+"."+minor)
}

// versionLabel is ver, marked if it is untested.
func versionLabel(ver string) string {
	if untested(ver) {
		return ver + ", untested"
	}
	return ver
}
