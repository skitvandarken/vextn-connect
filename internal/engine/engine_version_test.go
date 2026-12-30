package engine

import "testing"

func TestParseEngineVersion(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"1.106.6-1-t30c547a20-g232ccd588\n  tailscale commit: 30c547a20\n", "1.106.6"},
		{"\n  v1.98.8\r\n", "1.98.8"},
		{"V1.64.0+build1", "1.64.0"},
		{"1.98", "1.98"},
		{"", ""},
		{"not-a-version", ""},
		{"1.2.x", ""},
	}
	for _, tc := range cases {
		if got := ParseEngineVersion(tc.in); got != tc.want {
			t.Errorf("ParseEngineVersion(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCompareSemVer(t *testing.T) {
	cases := []struct {
		a, b   string
		want   int
		wantOK bool
	}{
		{"1.98.8", "1.106.6", -1, true},
		{"1.106.6", "1.98.8", 1, true},
		{"1.98.8", "1.98.8", 0, true},
		{"1.64.0", "1.98.8", -1, true},
		{"1.98", "1.98.0", 0, true},
		{"bad", "1.98.8", 0, false},
	}
	for _, tc := range cases {
		got, ok := CompareSemVer(tc.a, tc.b)
		if got != tc.want || ok != tc.wantOK {
			t.Errorf("CompareSemVer(%q, %q) = (%d, %v), want (%d, %v)", tc.a, tc.b, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestShouldReplaceEngine(t *testing.T) {
	cases := []struct {
		inst, target  string
		wantReplace   bool
		wantUninstall bool
	}{
		{"", "1.98.8", true, false},
		{"1.98.8", "1.98.8", false, false},
		{"1.98.8-t123", "1.98.8", false, false},
		{"1.64.0", "1.98.8", true, false},
		{"1.106.6", "1.98.8", true, true},
		{"1.106.6", "", false, false},
	}
	for _, tc := range cases {
		rep, uninst := ShouldReplaceEngine(tc.inst, tc.target)
		if rep != tc.wantReplace || uninst != tc.wantUninstall {
			t.Errorf("ShouldReplaceEngine(%q, %q) = (%v, %v), want (%v, %v)",
				tc.inst, tc.target, rep, uninst, tc.wantReplace, tc.wantUninstall)
		}
	}
}

func TestExtractProductGUID(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`MsiExec.exe /X{12345678-1234-1234-1234-1234567890AB}`, `{12345678-1234-1234-1234-1234567890AB}`},
		{`{aabbccdd-1122-3344-5566-778899aabbcc}`, `{aabbccdd-1122-3344-5566-778899aabbcc}`},
		{`no-guid-here`, ""},
	}
	for _, tc := range cases {
		if got := ExtractProductGUID(tc.in); got != tc.want {
			t.Errorf("ExtractProductGUID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
