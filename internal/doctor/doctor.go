// Package doctor checks cross-boundary health and prints exact fixes.
// The probe set depends on the side: WSL checks the bridge into
// Windows, Windows checks the bridge into WSL, plain Linux gets one
// clear failure instead of six misleading ones.
package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/shanewas/wslx/internal/detect"
	"github.com/shanewas/wslx/internal/pwshx"
	"github.com/shanewas/wslx/internal/winrun"
	"github.com/shanewas/wslx/internal/wslrun"
)

// Check is one health gate: OK plus the Fix command when failing.
type Check struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Fix  string `json:"fix"`
}

// Probe yields one Check.
type Probe func() Check

// WslConfPath is where WSL reads per-distro settings.
var WslConfPath = "/etc/wsl.conf"

// RunWith runs the given probes in order.
func RunWith(probes []Probe) []Check {
	out := make([]Check, 0, len(probes))
	for _, p := range probes {
		out = append(out, p())
	}
	return out
}

// LocalVersion is this side's wslx version, set by the CLI entry
// point before Run; the skew probe compares the other side to it.
var LocalVersion = "dev"

// Probes returns the live-machine probe set for the current side.
func Probes() []Probe {
	switch detect.DetectSide() {
	case detect.SideWindows:
		return []Probe{checkWslExe, checkDefaultDistro, checkPwsh, checkVersionSkew}
	case detect.SideWSL:
		p := []Probe{checkInteropConf, checkBinfmt}
		if detect.IsWSL2() {
			p = append(p, checkSocket)
		}
		return append(p, checkWindowsPathConf, checkWslpath, checkWslExe, checkPwsh, checkDistro, checkVersionSkew)
	default:
		return []Probe{checkSide}
	}
}

// Run runs the live-machine probe set.
func Run() []Check {
	return RunWith(Probes())
}

func checkSide() Check {
	return Check{
		Name: "running inside WSL or on Windows",
		OK:   false,
		Fix:  "wslx bridges Windows and WSL; this is plain " + runtime.GOOS + ". Install it inside a WSL distro or on Windows",
	}
}

func checkInteropConf() Check {
	return Check{
		Name: "wsl.conf keeps interop on",
		OK:   !wslConfFalse(WslConfPath, "interop", "enabled"),
		Fix:  "In /etc/wsl.conf set [interop] enabled=true (or drop the line), then from Windows run `wsl --shutdown` and reopen WSL",
	}
}

func checkBinfmt() Check {
	return Check{
		Name: "binfmt WSLInterop present",
		OK:   detect.BinfmtPresent(),
		Fix:  "Run `wsl --update` from Windows (systemd-binfmt clears the entry on older WSL), then `wsl --shutdown`, reopen WSL and re-run `wslx doctor`",
	}
}

func checkSocket() Check {
	sock := os.Getenv("WSL_INTEROP")
	return Check{
		Name: "interop socket live",
		OK:   sock != "" && detect.Exists(sock),
		Fix:  "Reopen your WSL shell so WSL_INTEROP points at a live socket. Inside tmux/screen: export WSL_INTEROP=$(ls -t /run/WSL/*_interop | head -1). Still failing: `wsl --shutdown` from Windows",
	}
}

func checkWindowsPathConf() Check {
	return Check{
		Name: "wsl.conf appends the Windows PATH",
		OK:   !wslConfFalse(WslConfPath, "interop", "appendWindowsPath"),
		Fix:  "Only tools under C:\\Windows\\System32 resolve by name. To run any Windows tool, set [interop] appendWindowsPath=true in /etc/wsl.conf, then `wsl --shutdown` from Windows",
	}
}

func checkWslpath() Check {
	_, err := exec.LookPath("wslpath")
	return Check{
		Name: "wslpath present",
		OK:   err == nil,
		Fix:  "Ensure /usr/bin/wslpath exists (repair or reinstall your WSL distro)",
	}
}

func checkPwsh() Check {
	_, err := pwshx.Resolve()
	return Check{
		Name: "pwsh present",
		OK:   err == nil,
		Fix:  "Install PowerShell 7 on Windows: winget install Microsoft.PowerShell",
	}
}

func checkWslExe() Check {
	_, err := winrun.Resolve("wsl.exe")
	return Check{
		Name: "wsl.exe present",
		OK:   err == nil,
		Fix:  "Install WSL from an elevated Windows PowerShell: wsl --install",
	}
}

func checkDefaultDistro() Check {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := exec.CommandContext(ctx, "wsl.exe", "-e", "true").Run()
	return Check{
		Name: "default distro boots",
		OK:   err == nil,
		Fix:  "Run `wsl -e true` to see the error. No distro: wsl --install -d Ubuntu. Wrong default: wsl --set-default <name> (list: wsl -l -v)",
	}
}

func checkDistro() Check {
	return Check{
		Name: "distro known",
		OK:   detect.Distro() != "",
		Fix:  "Set WSL_DISTRO_NAME or pass --distro <name> (list distros with: wsl -l -q)",
	}
}

func checkVersionSkew() Check {
	otherSide := "Windows side"
	if detect.DetectSide() == detect.SideWindows {
		otherSide = "WSL side"
	}
	return skewCheck(LocalVersion, otherSide, queryOtherVersion)
}

// skewCheck compares this side's version with the other side's, as
// reported by query. A query failure is a failing check with the
// cause, never a hang: the live query runs under a timeout.
func skewCheck(local, otherSide string, query func() (string, error)) Check {
	name := "wslx version matches the " + otherSide
	other, err := query()
	if err != nil {
		return Check{
			Name: name,
			OK:   false,
			Fix:  fmt.Sprintf("Could not read the %s wslx version (%v). wslx must be installed on both sides; install it on the %s (see Install in README.md), then re-run `wslx doctor`", otherSide, err, otherSide),
		}
	}
	if normalizeVersion(local) == normalizeVersion(other) {
		return Check{Name: name, OK: true}
	}
	return Check{
		Name: name,
		OK:   false,
		Fix:  fmt.Sprintf("This side runs wslx %s but the %s runs %s. Install the same release on the older side (see Install in README.md): `winget install Shanewas.wslx` on Windows, the release tarball or package in WSL", normalizeVersion(local), otherSide, normalizeVersion(other)),
	}
}

// winVersionArgv builds the argv that asks the Windows-side wslx for
// its version: the resolved wslx.exe plus the version command.
func winVersionArgv(exe string) []string {
	return []string{exe, "version"}
}

// wslVersionArgv builds the argv that asks the WSL-side wslx for its
// version. It hops through a login shell (`bash -lc`, the documented
// pattern for shell features) because `wsl.exe -e` direct exec does
// not get the login PATH, and the README installs the WSL binary in
// ~/.local/bin, which only the login PATH carries. The shell string
// is a fixed constant; no input reaches it.
func wslVersionArgv(wslExe string) []string {
	return wslrun.HopArgv(wslExe, "", []string{"bash", "-lc", "wslx version"})
}

// queryOtherVersion runs the other side's `wslx version` through the
// usual launch path for that direction and parses what it prints.
func queryOtherVersion() (string, error) {
	var argv []string
	switch detect.DetectSide() {
	case detect.SideWSL:
		exe, err := winrun.Resolve("wslx.exe")
		if err != nil {
			return "", err
		}
		argv = winVersionArgv(exe)
	case detect.SideWindows:
		argv = wslVersionArgv("wsl.exe")
	default:
		return "", fmt.Errorf("no other side to query from %s", runtime.GOOS)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).Output()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("timed out after 30s running `%s`", strings.Join(argv, " "))
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return "", fmt.Errorf("`%s` failed: %s", strings.Join(argv, " "), strings.TrimSpace(string(ee.Stderr)))
		}
		return "", err
	}
	return parseVersionOutput(string(out))
}

// parseVersionOutput extracts the version from the other side's
// `wslx version` output: the human form ("wslx 0.1.2"), the --json
// form, or a bare version. NUL bytes are dropped first, since a
// Windows hop can deliver UTF-16 text.
func parseVersionOutput(out string) (string, error) {
	out = strings.TrimSpace(strings.ReplaceAll(out, "\x00", ""))
	if out == "" {
		return "", errors.New("empty version output")
	}
	if strings.HasPrefix(out, "{") {
		var j struct {
			Version string `json:"version"`
		}
		if err := json.Unmarshal([]byte(out), &j); err == nil && j.Version != "" {
			return checkedVersion(j.Version)
		}
		return "", fmt.Errorf("unreadable version output %q", out)
	}
	fields := strings.Fields(out)
	v := fields[0]
	if v == "wslx" {
		if len(fields) < 2 {
			return "", fmt.Errorf("unreadable version output %q", out)
		}
		v = fields[1]
	}
	return checkedVersion(v)
}

// checkedVersion normalizes v and rejects anything that is not a
// release version or a dev build.
func checkedVersion(v string) (string, error) {
	n := normalizeVersion(v)
	if n == "dev" || (n != "" && n[0] >= '0' && n[0] <= '9') {
		return n, nil
	}
	return "", fmt.Errorf("unreadable version %q", v)
}

// normalizeVersion drops the leading v a `go install` build records,
// so both sides compare on the release number alone.
func normalizeVersion(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

// wslConfFalse reports whether the INI file at path sets key=false
// under [section]. A missing file or key means the default, true.
func wslConfFalse(path, section, key string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	in := false
	for _, line := range strings.Split(string(b), "\n") {
		line, _, _ = strings.Cut(line, "#")
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			in = strings.EqualFold(line, "["+section+"]")
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if in && ok && strings.EqualFold(strings.TrimSpace(k), key) {
			return strings.EqualFold(strings.TrimSpace(v), "false")
		}
	}
	return false
}

// FormatHuman renders checks as ok/FAIL lines with fix guidance.
func FormatHuman(checks []Check) string {
	var b strings.Builder
	ok := 0
	for _, c := range checks {
		if c.OK {
			ok++
			fmt.Fprintf(&b, "ok   %s\n", c.Name)
		} else {
			fmt.Fprintf(&b, "FAIL %s\n     fix: %s\n", c.Name, c.Fix)
		}
	}
	fmt.Fprintf(&b, "%d/%d checks green\n", ok, len(checks))
	return b.String()
}

// FormatJSON renders checks as indented JSON.
func FormatJSON(checks []Check) string {
	if checks == nil {
		checks = []Check{}
	}
	b, _ := json.MarshalIndent(checks, "", "  ")
	return string(b) + "\n"
}
