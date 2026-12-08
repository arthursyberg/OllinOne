package apppackage

import (
	"strconv"
	"strings"
)

// CompareVersions orders two versions the checker accepts (semantic
// versions such as 1.2.0 or 1.3.0-beta.1) by Semantic Versioning's
// precedence: -1 when a is older than b, 1 when it is newer, 0 when they
// are equal. Build metadata (+...) does not count.
func CompareVersions(a, b string) int {
	a, _, _ = strings.Cut(a, "+")
	b, _, _ = strings.Cut(b, "+")
	ac, apre, _ := strings.Cut(a, "-")
	bc, bpre, _ := strings.Cut(b, "-")
	if c := compareFields(strings.Split(ac, "."), strings.Split(bc, ".")); c != 0 {
		return c
	}
	switch {
	case apre == bpre:
		return 0
	case apre == "": // a release is newer than its pre-releases
		return 1
	case bpre == "":
		return -1
	}
	return compareFields(strings.Split(apre, "."), strings.Split(bpre, "."))
}

// compareFields compares dot-separated identifiers: numbers by value and
// before text, text by ASCII order, and a shorter list first when one is
// the start of the other.
func compareFields(a, b []string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		an, aerr := strconv.ParseUint(a[i], 10, 64)
		bn, berr := strconv.ParseUint(b[i], 10, 64)
		switch {
		case aerr == nil && berr == nil:
			if an != bn {
				if an < bn {
					return -1
				}
				return 1
			}
		case aerr == nil:
			return -1
		case berr == nil:
			return 1
		default:
			if c := strings.Compare(a[i], b[i]); c != 0 {
				return c
			}
		}
	}
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	}
	return 0
}
