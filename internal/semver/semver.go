package semver

import (
	"fmt"
	"regexp"
	"strconv"
)

var pattern = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

type Version struct {
	Major, Minor, Patch int
}

func (v Version) String() string {
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
}

func Parse(s string) (Version, error) {
	if !pattern.MatchString(s) {
		return Version{}, fmt.Errorf("invalid version %q: expected major.minor.patch", s)
	}
	var parts [3]int
	start := 0
	idx := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == '.' {
			n, err := strconv.Atoi(s[start:i])
			if err != nil || n < 0 {
				return Version{}, fmt.Errorf("invalid version %q", s)
			}
			parts[idx] = n
			idx++
			start = i + 1
		}
	}
	return Version{Major: parts[0], Minor: parts[1], Patch: parts[2]}, nil
}

func Compare(a, b Version) int {
	if a.Major != b.Major {
		if a.Major < b.Major {
			return -1
		}
		return 1
	}
	if a.Minor != b.Minor {
		if a.Minor < b.Minor {
			return -1
		}
		return 1
	}
	if a.Patch != b.Patch {
		if a.Patch < b.Patch {
			return -1
		}
		return 1
	}
	return 0
}
