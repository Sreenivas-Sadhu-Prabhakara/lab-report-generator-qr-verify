package lab

import (
	"encoding/json"
	"testing"
)

// TestParseDecReadsWhatALabTypes covers the forms a result arrives in, and
// refuses everything else rather than guessing.
func TestParseDecReadsWhatALabTypes(t *testing.T) {
	good := []struct {
		raw   string
		print string
	}{
		{"13.5", "13.5"},
		{"13", "13"},
		{"13.0", "13.0"},
		{"13.00", "13.00"},
		{" 0.004 ", "0.004"},
		{"+7.25", "7.25"},
		{"-2", "-2"},
		{"-0.5", "-0.5"},
		{"0", "0"},
		{".5", "0.5"},
		{"0.000001", "0.000001"},
		{"123456", "123456"},
	}
	for _, c := range good {
		d, err := ParseDec(c.raw)
		if err != nil {
			t.Errorf("%q was refused: %v", c.raw, err)
			continue
		}
		if d.String() != c.print {
			t.Errorf("%q prints as %q, want %q", c.raw, d.String(), c.print)
		}
	}

	bad := []string{"", "  ", "abc", "1.2.3", "5,2", "< 0.01", "13.5 g/dL", "1e5", "13.", "-", "+", "0.0000001", "nil", "trace"}
	for _, raw := range bad {
		if d, err := ParseDec(raw); err == nil {
			t.Errorf("%q was read as %s; it must be refused", raw, d)
		}
	}
}

// TestDecCmpIsExactAtTheBoundary is the reason this type exists. These are the
// comparisons a float64 gets wrong, and a wrong one here is a wrong flag on a
// patient report.
func TestDecCmpIsExactAtTheBoundary(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"13.0", "13", 0},
		{"13.00", "13.0", 0},
		{"13", "13.000000", 0},
		{"0.1", "0.10", 0},
		{"-0", "0", 0},
		{"13.0", "13.01", -1},
		{"13.01", "13.0", 1},
		{"0.3", "0.30000", 0},
		{"4.999999", "5", -1},
		{"5.000001", "5", 1},
		{"-2.5", "-2.50", 0},
		{"-2.5", "-2.4", -1},
		{"-2.4", "-2.5", 1},
		{"-0.001", "0", -1},
		{"0", "-0.001", 1},
		{"200", "199.999999", 1},
	}
	for _, c := range cases {
		got := MustParseDec(c.a).Cmp(MustParseDec(c.b))
		if got != c.want {
			t.Errorf("%s compared with %s = %d, want %d", c.a, c.b, got, c.want)
		}
		if reverse := MustParseDec(c.b).Cmp(MustParseDec(c.a)); reverse != -c.want {
			t.Errorf("%s compared with %s = %d, want %d (the comparison is not symmetric)", c.b, c.a, reverse, -c.want)
		}
	}
}

// TestDecCmpSurvivesLargeScales checks the overflow path still orders values
// correctly rather than silently returning equal.
func TestDecCmpSurvivesLargeScales(t *testing.T) {
	huge := Dec{Units: 9000000000000000000, Scale: 0}
	small := Dec{Units: 1, Scale: 6}
	if huge.Cmp(small) != 1 || small.Cmp(huge) != -1 {
		t.Error("a very large value did not compare above a very small one")
	}
	if huge.Cmp(huge) != 0 {
		t.Error("a very large value did not compare equal to itself")
	}
	negative := Dec{Units: -9000000000000000000, Scale: 0}
	if negative.Cmp(small) != -1 || small.Cmp(negative) != 1 {
		t.Error("a very large negative value did not compare below a small positive one")
	}
}

// TestDecJSONRoundTrip checks a value survives the data file as the digits the
// lab typed, not as a float.
func TestDecJSONRoundTrip(t *testing.T) {
	for _, raw := range []string{"13.5", "13.0", "0.004", "-2", "0"} {
		encoded, err := json.Marshal(MustParseDec(raw))
		if err != nil {
			t.Fatal(err)
		}
		if string(encoded) != `"`+raw+`"` && string(encoded) != `"`+MustParseDec(raw).String()+`"` {
			t.Errorf("%q encoded as %s", raw, encoded)
		}
		var back Dec
		if err := json.Unmarshal(encoded, &back); err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		if back.Cmp(MustParseDec(raw)) != 0 || back.String() != MustParseDec(raw).String() {
			t.Errorf("%q came back as %s", raw, back)
		}
	}

	// A hand-edited data file with a bare number still loads.
	var back Dec
	if err := json.Unmarshal([]byte("13.5"), &back); err != nil {
		t.Fatalf("a bare JSON number was refused: %v", err)
	}
	if back.String() != "13.5" {
		t.Errorf("a bare JSON number came back as %s", back)
	}

	// An empty string is the zero value, not an error: a blank limit.
	if err := json.Unmarshal([]byte(`""`), &back); err != nil {
		t.Fatalf("an empty string was refused: %v", err)
	}
}

// TestLimitBoundaryBehaviour pins the two kinds of limit one value at a time.
func TestLimitBoundaryBehaviour(t *testing.T) {
	inclusive := Limit{Set: true, Value: MustParseDec("13.0"), Inclusive: true}
	exclusive := Limit{Set: true, Value: MustParseDec("13.0"), Inclusive: false}
	unset := Limit{}

	cases := []struct {
		value                                      string
		belowIncl, belowExcl, aboveIncl, aboveExcl bool
	}{
		{"12.99", true, true, false, false},
		{"13.0", false, true, false, true},
		{"13", false, true, false, true},
		{"13.01", false, false, true, true},
	}
	for _, c := range cases {
		v := MustParseDec(c.value)
		if got := inclusive.Below(v); got != c.belowIncl {
			t.Errorf("%s below an inclusive lower limit = %v, want %v", c.value, got, c.belowIncl)
		}
		if got := exclusive.Below(v); got != c.belowExcl {
			t.Errorf("%s below an exclusive lower limit = %v, want %v", c.value, got, c.belowExcl)
		}
		if got := inclusive.Above(v); got != c.aboveIncl {
			t.Errorf("%s above an inclusive upper limit = %v, want %v", c.value, got, c.aboveIncl)
		}
		if got := exclusive.Above(v); got != c.aboveExcl {
			t.Errorf("%s above an exclusive upper limit = %v, want %v", c.value, got, c.aboveExcl)
		}
		if unset.Below(v) || unset.Above(v) {
			t.Errorf("%s fell outside a limit that was never set", c.value)
		}
	}
}
