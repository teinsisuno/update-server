package semver

import "testing"

func TestParseValid(t *testing.T) {
	cases := map[string]Version{
		"1.2.3":   {1, 2, 3},
		"0.0.0":   {0, 0, 0},
		"10.20.30": {10, 20, 30},
	}
	for in, want := range cases {
		got, err := Parse(in)
		if err != nil {
			t.Errorf("Parse(%q) unexpected error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("Parse(%q) = %+v, want %+v", in, got, want)
		}
	}
}

func TestParseInvalid(t *testing.T) {
	bad := []string{"", "1", "1.2", "v1.2.3", "1.2.3-beta", "1.2.3+build", "1.2.x", "-1.0.0", " 1.2.3", "1..2"}
	for _, in := range bad {
		if _, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) expected error, got nil", in)
		}
	}
}

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.10.0", "1.9.3", 1},
		{"2.0.0", "1.99.99", 1},
		{"1.2.3", "1.2.3", 0},
		{"1.2.4", "1.2.3", 1},
		{"1.2.3", "1.2.4", -1},
	}
	for _, c := range cases {
		a, _ := Parse(c.a)
		b, _ := Parse(c.b)
		if got := Compare(a, b); got != c.want {
			t.Errorf("Compare(%s,%s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
