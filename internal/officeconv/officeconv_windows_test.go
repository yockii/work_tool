//go:build windows

package officeconv

import "testing"

func TestExeOf(t *testing.T) {
	cases := map[string]string{
		`"D:\Tools\Kingsoft\WPS Office\12.1\office6\wps.exe" /prometheus /wps /Automation`: "wps.exe",
		`D:\Tools\Kingsoft\WPS Office\12.1\office6\et.exe /Automation`:                     "et.exe",
		`C:\PROGRA~1\MICROS~1\root\Office16\WINWORD.EXE /Automation`:                       "winword.exe",
	}
	for in, want := range cases {
		if got := exeOf(in); got != want {
			t.Errorf("exeOf(%q) = %q，期望 %q", in, got, want)
		}
	}
}
