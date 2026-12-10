package doctor

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeProbes() []Probe {
	return []Probe{
		func() Check { return Check{Name: "a green", OK: true} },
		func() Check { return Check{Name: "b red", OK: false, Fix: "run: fix-b"} },
	}
}

func TestRunWithFakes(t *testing.T) {
	checks := RunWith(fakeProbes())
	if len(checks) != 2 || !checks[0].OK || checks[1].OK || checks[1].Fix != "run: fix-b" {
		t.Fatalf("got %+v", checks)
	}
}

func TestLiveRunShape(t *testing.T) {
	checks := Run()
	if len(checks) == 0 {
		t.Fatal("no checks for this side")
	}
	for _, c := range checks {
		if c.Name == "" {
			t.Errorf("check with empty Name: %+v", c)
		}
		if !c.OK && c.Fix == "" {
			t.Errorf("failing check %q has empty Fix", c.Name)
		}
	}
	t.Logf("\n%s", FormatHuman(checks))
}

func TestFormatJSONShape(t *testing.T) {
	var decoded []Check
	if err := json.Unmarshal([]byte(FormatJSON(RunWith(fakeProbes()))), &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(decoded) != 2 || decoded[0].Name != "a green" || !decoded[0].OK {
		t.Fatalf("shape: %+v", decoded)
	}
	if decoded[1].OK || decoded[1].Fix != "run: fix-b" {
		t.Fatalf("shape: %+v", decoded)
	}
	if got := FormatJSON(nil); got != "[]\n" {
		t.Fatalf("nil checks: %q", got)
	}
}

func TestFormatHuman(t *testing.T) {
	out := FormatHuman(RunWith(fakeProbes()))
	if !strings.Contains(out, "ok   a green") || !strings.Contains(out, "FAIL b red") {
		t.Fatalf("human:\n%s", out)
	}
	if !strings.Contains(out, "fix: run: fix-b") || !strings.Contains(out, "1/2 checks green") {
		t.Fatalf("human lacks fix or tally:\n%s", out)
	}
}

func TestWinVersionArgv(t *testing.T) {
	got := winVersionArgv("/mnt/c/Users/me/wslx/wslx.exe")
	want := []string{"/mnt/c/Users/me/wslx/wslx.exe", "version"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestWslVersionArgv(t *testing.T) {
	got := wslVersionArgv("wsl.exe")
	want := []string{"wsl.exe", "-e", "bash", "-lc", "wslx version"}
	if len(got) != len(want) {
		t.Fatalf("got %q want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %q want %q", got, want)
		}
	}
}

func TestParseVersionOutput(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "wslx 0.1.2\n", want: "0.1.2"},
		{in: "wslx v0.1.2\n", want: "0.1.2"},
		{in: "0.1.2\n", want: "0.1.2"},
		{in: "wslx dev\n", want: "dev"},
		{in: `{"version":"0.1.2"}`, want: "0.1.2"},
		{in: "w\x00s\x00l\x00x\x00 \x000\x00.\x001\x00.\x002\x00\n", want: "0.1.2"},
		{in: "", wantErr: true},
		{in: "  \n", wantErr: true},
		{in: "wslx\n", wantErr: true},
		{in: "wslx hello\n", wantErr: true},
		{in: `{"version":""}`, wantErr: true},
		{in: "{not json", wantErr: true},
	}
	for _, c := range cases {
		got, err := parseVersionOutput(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("parseVersionOutput(%q) = %q, want error", c.in, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("parseVersionOutput(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}

func fakeQuery(version string, err error) func() (string, error) {
	return func() (string, error) { return version, err }
}

func TestSkewCheckMatch(t *testing.T) {
	c := skewCheck("0.1.2", "Windows side", fakeQuery("0.1.2", nil))
	if !c.OK {
		t.Fatalf("match must pass: %+v", c)
	}
	if c.Name != "wslx version matches the Windows side" {
		t.Fatalf("name: %q", c.Name)
	}
	c = skewCheck("v0.1.2", "WSL side", fakeQuery("0.1.2", nil))
	if !c.OK {
		t.Fatalf("v-prefixed local must match bare other side: %+v", c)
	}
}

func TestSkewCheckMismatch(t *testing.T) {
	c := skewCheck("0.1.2", "Windows side", fakeQuery("0.1.1", nil))
	if c.OK {
		t.Fatalf("mismatch must fail: %+v", c)
	}
	if !strings.Contains(c.Fix, "0.1.2") || !strings.Contains(c.Fix, "0.1.1") {
		t.Fatalf("fix must name both versions: %q", c.Fix)
	}
	if !strings.Contains(c.Fix, "same release") {
		t.Fatalf("fix must say to install the same release: %q", c.Fix)
	}
}

func TestSkewCheckOtherSideMissing(t *testing.T) {
	c := skewCheck("0.1.2", "WSL side", fakeQuery("", errors.New(`"wslx" not found on the Windows side`)))
	if c.OK {
		t.Fatalf("unreachable other side must fail: %+v", c)
	}
	if !strings.Contains(c.Fix, "not found") || !strings.Contains(c.Fix, "both sides") {
		t.Fatalf("fix must carry the cause and the both-sides install: %q", c.Fix)
	}
}

func TestWslConfFalse(t *testing.T) {
	conf := filepath.Join(t.TempDir(), "wsl.conf")
	body := `
[boot]
systemd = true

[automount]
enabled = false

[Interop]
# enabled = false
appendWindowsPath = FALSE   # trimmed PATH
`
	if err := os.WriteFile(conf, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if wslConfFalse(conf, "interop", "enabled") {
		t.Error("commented-out enabled=false must not count")
	}
	if !wslConfFalse(conf, "interop", "appendWindowsPath") {
		t.Error("appendWindowsPath = FALSE with trailing comment must count")
	}
	if wslConfFalse(conf, "interop", "systemd") {
		t.Error("key from another section leaked")
	}
	if wslConfFalse(filepath.Join(t.TempDir(), "missing"), "interop", "enabled") {
		t.Error("missing file must mean default (true)")
	}
}
