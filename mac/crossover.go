package main

// CrossOver bottles: put the HaptiPad XInput DLL in, set the DLL overrides, take it out again.
// The original DLLs are kept next to ours (*.haptipad-orig) and come back on uninstall.

import (
	"bufio"
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
)

//go:embed dlls/x64/haptipad_xinput.dll dlls/x86/haptipad_xinput.dll
var dllFS embed.FS

func dllData(arch string) ([]byte, error) {
	return dllFS.ReadFile("dlls/" + arch + "/haptipad_xinput.dll")
}

var xinputNames = []string{"xinput1_1", "xinput1_2", "xinput1_3", "xinput1_4", "xinput9_1_0"}

const (
	dllMarker     = "Haptipad-XInput-DLL"
	backupSuffix  = ".haptipad-orig"
	overrideValue = "native,builtin"
	overridesKey  = `[software\\wine\\dlloverrides]` // section header as user.reg spells it, lower-cased
	regImportFile = "haptipad-overrides.reg"
)

func bottlesDir() string {
	if env := os.Getenv("HAPTIPAD_BOTTLES_DIR"); env != "" {
		return env
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "Application Support", "CrossOver", "Bottles")
}

type Bottle struct {
	Name string
	Path string
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func listBottles() []Bottle {
	root := bottlesDir()
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []Bottle
	for _, e := range entries {
		p := filepath.Join(root, e.Name())
		if isDir(filepath.Join(p, "drive_c")) {
			out = append(out, Bottle{e.Name(), p})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func bottleArch(bottle string) string {
	if f, err := os.Open(filepath.Join(bottle, "system.reg")); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for i := 0; i < 30 && sc.Scan(); i++ {
			if line := strings.TrimSpace(sc.Text()); strings.HasPrefix(line, "#arch=") {
				return strings.SplitN(line, "=", 2)[1]
			}
		}
	}
	if isDir(filepath.Join(bottle, "drive_c", "windows", "syswow64")) {
		return "win64"
	}
	return "win32"
}

type dllTarget struct{ path, arch string }

func dllTargets(bottle string) []dllTarget {
	win := filepath.Join(bottle, "drive_c", "windows")
	dirs := [][2]string{{"system32", "x86"}}
	if bottleArch(bottle) == "win64" {
		dirs = [][2]string{{"system32", "x64"}, {"syswow64", "x86"}}
	}
	var out []dllTarget
	for _, d := range dirs {
		dir := filepath.Join(win, d[0])
		if !isDir(dir) {
			continue
		}
		for _, n := range xinputNames {
			out = append(out, dllTarget{filepath.Join(dir, n+".dll"), d[1]})
		}
	}
	return out
}

func isOurs(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return bytes.Contains(data, []byte(dllMarker))
}

func findBackup(target string) string {
	if _, err := os.Stat(target + backupSuffix); err == nil {
		return target + backupSuffix
	}
	return ""
}

// readOverrides returns the DllOverrides values from user.reg (what CrossOver last saved).
func readOverrides(bottle string) map[string]string {
	res := map[string]string{}
	data, err := os.ReadFile(filepath.Join(bottle, "user.reg"))
	if err != nil {
		return res
	}
	inside := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "[") {
			inside = strings.HasPrefix(strings.ToLower(line), overridesKey)
			continue
		}
		if inside && strings.HasPrefix(line, `"`) && strings.Contains(line, `"="`) {
			k, v, _ := strings.Cut(line, `"="`)
			res[strings.ToLower(k[1:])] = strings.TrimRight(strings.TrimRightFunc(v, unicode.IsSpace), `"`)
		}
	}
	return res
}

type regValue struct {
	name, value string
	remove      bool
}

// editUserReg sets (or removes) DllOverrides values directly in user.reg. Only safe while the
// bottle is closed: a running wineserver writes its own copy back when it exits.
func editUserReg(path string, values []regValue) error {
	text := "WINE REGISTRY Version 2\n"
	data, err := os.ReadFile(path)
	exists := err == nil
	if exists {
		text = string(data)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if n := len(lines); n > 0 && !strings.HasSuffix(lines[n-1], "\n") {
		lines[n-1] += "\n"
	}
	var newValues []string
	for _, v := range values {
		if !v.remove {
			newValues = append(newValues, fmt.Sprintf("\"%s\"=\"%s\"\n", v.name, v.value))
		}
	}
	start := -1
	for i, l := range lines {
		if strings.HasPrefix(strings.ToLower(l), overridesKey) {
			start = i
			break
		}
	}
	if start < 0 {
		if len(newValues) == 0 {
			return nil
		}
		lines = append(lines, "\n", fmt.Sprintf("[Software\\\\Wine\\\\DllOverrides] %d\n", time.Now().Unix()))
		lines = append(lines, newValues...)
	} else {
		end := start + 1
		for end < len(lines) && strings.TrimSpace(lines[end]) != "" && !strings.HasPrefix(lines[end], "[") {
			end++
		}
		var section []string
		for _, l := range lines[start+1 : end] {
			ll := strings.ToLower(l)
			ours := false
			for _, v := range values {
				if strings.HasPrefix(ll, `"`+strings.ToLower(v.name)+`"=`) {
					ours = true
					break
				}
			}
			if !ours {
				section = append(section, l)
			}
		}
		out := append([]string{}, lines[:start+1]...)
		out = append(out, section...)
		out = append(out, newValues...)
		lines = append(out, lines[end:]...)
	}
	if exists {
		if backup := path + ".haptipad-bak"; !fileExists(backup) {
			if err := os.WriteFile(backup, data, 0o644); err != nil {
				return err
			}
		}
	}
	tmp := path + ".haptipad-tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, "")), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// replaceFile puts a new file in place with a rename, so a game that has the old DLL loaded
// keeps its copy instead of seeing it change under its feet.
func replaceFile(path string, data []byte) error {
	tmp := path + ".haptipad-new"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// crossoverWine finds CrossOver's wine launcher; app is the CrossOver.app it belongs to.
func crossoverWine(explicit string) (wine, app string) {
	candidates := []string{explicit}
	if explicit == "" {
		if env := os.Getenv("HAPTIPAD_CROSSOVER"); env != "" {
			candidates = []string{env}
		} else {
			home, _ := os.UserHomeDir()
			candidates = []string{"/Applications/CrossOver.app", filepath.Join(home, "Applications", "CrossOver.app")}
		}
	}
	for _, c := range candidates {
		p := c
		if strings.HasSuffix(p, ".app") {
			p = filepath.Join(p, "Contents", "SharedSupport", "CrossOver", "bin", "wine")
		}
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
			return p, c
		}
	}
	return "", ""
}

func runCmd(timeout time.Duration, name string, args ...string) (stdout, stderr string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	err = cmd.Run()
	if ctx.Err() != nil {
		err = fmt.Errorf("%s did not finish in %s", filepath.Base(name), timeout)
	}
	return o.String(), e.String(), err
}

func lastChars(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[len(r)-n:])
	}
	return s
}

// setOverridesCLI sets the overrides through CrossOver's own `reg`, which works while the
// bottle is running, and checks them with `reg query`.
func setOverridesCLI(wine, bottle string, install bool) (bool, string) {
	lines := []string{"REGEDIT4", "", `[HKEY_CURRENT_USER\Software\Wine\DllOverrides]`}
	for _, n := range xinputNames {
		if install {
			lines = append(lines, fmt.Sprintf(`"%s"="%s"`, n, overrideValue))
		} else {
			lines = append(lines, fmt.Sprintf(`"%s"=-`, n))
		}
	}
	regFile := filepath.Join(bottle, "drive_c", regImportFile)
	if err := os.WriteFile(regFile, []byte(strings.Join(lines, "\r\n")+"\r\n"), 0o644); err != nil {
		return false, err.Error()
	}
	name := filepath.Base(bottle)
	out, errOut, err := runCmd(180*time.Second, wine, "--bottle", name, "reg", "import", `C:\`+regImportFile)
	os.Remove(regFile)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			msg := errOut
			if strings.TrimSpace(msg) == "" {
				msg = out
			}
			if strings.TrimSpace(msg) == "" {
				msg = err.Error()
			}
			return false, lastChars(msg, 400)
		}
		return false, err.Error()
	}
	q, _, err := runCmd(120*time.Second, wine, "--bottle", name, "reg", "query", `HKCU\Software\Wine\DllOverrides`)
	if err != nil && q == "" {
		return false, "reg query failed: " + err.Error()
	}
	q = strings.ToLower(q)
	var present []string
	for _, n := range xinputNames {
		if strings.Contains(q, n) {
			present = append(present, n)
		}
	}
	if install && len(present) != len(xinputNames) {
		return false, "reg query does not show every override"
	}
	if !install && len(present) > 0 {
		return false, "reg query still shows overrides: " + strings.Join(present, ", ")
	}
	return true, ""
}

// installBottle copies the DLL over every xinput*.dll and sets the overrides.
// method: "auto" (CrossOver's reg when CrossOver is found, else user.reg), "cli" or "file".
func installBottle(bottle, method, wine string, logf func(string)) bool {
	name := filepath.Base(bottle)
	targets := dllTargets(bottle)
	if len(targets) == 0 {
		logf(fmt.Sprintf("❌ %s: drive_c/windows/system32 not found", name))
		return false
	}
	for _, t := range targets {
		data, err := dllData(t.arch)
		if err == nil && fileExists(t.path) && !isOurs(t.path) && findBackup(t.path) == "" {
			var orig []byte
			if orig, err = os.ReadFile(t.path); err == nil {
				err = os.WriteFile(t.path+backupSuffix, orig, 0o644)
			}
		}
		if err == nil {
			err = replaceFile(t.path, data)
		}
		if err != nil {
			logf(fmt.Sprintf("❌ %s: %v", name, err))
			return false
		}
	}
	logf(fmt.Sprintf("✅ %s: %d DLLs copied (%s)", name, len(targets), bottleArch(bottle)))
	return applyOverrides(bottle, true, method, wine, logf)
}

// uninstallBottle puts the original DLLs back (or removes ours) and drops the overrides.
func uninstallBottle(bottle, method, wine string, logf func(string)) bool {
	name := filepath.Base(bottle)
	restored, removed := 0, 0
	for _, t := range dllTargets(bottle) {
		if !isOurs(t.path) {
			continue
		}
		var err error
		if backup := findBackup(t.path); backup != "" {
			err = os.Rename(backup, t.path)
			restored++
		} else {
			err = os.Remove(t.path)
			removed++
		}
		if err != nil {
			logf(fmt.Sprintf("❌ %s: %v", name, err))
			return false
		}
	}
	logf(fmt.Sprintf("✅ %s: %d original DLLs restored, %d removed", name, restored, removed))
	return applyOverrides(bottle, false, method, wine, logf)
}

func applyOverrides(bottle string, install bool, method, wine string, logf func(string)) bool {
	name := filepath.Base(bottle)
	verb := map[bool]string{true: "set", false: "removed"}[install]
	if method == "cli" || (method == "auto" && wine != "") {
		if wine == "" {
			logf("❌ CrossOver.app not found; pass --crossover /path/to/CrossOver.app or use --method file")
			return false
		}
		if ok, msg := setOverridesCLI(wine, bottle, install); !ok {
			logf(fmt.Sprintf("❌ %s: CrossOver reg failed: %s", name, msg))
			logf("   Quit every program in this bottle and retry with --method file")
			return false
		}
		logf(fmt.Sprintf("✅ %s: DLL overrides %s through CrossOver", name, verb))
		return true
	}
	values := make([]regValue, 0, len(xinputNames))
	for _, n := range xinputNames {
		values = append(values, regValue{name: n, value: overrideValue, remove: !install})
	}
	if err := editUserReg(filepath.Join(bottle, "user.reg"), values); err != nil {
		logf(fmt.Sprintf("❌ %s: user.reg: %v", name, err))
		return false
	}
	where := map[bool]string{true: "written to", false: "removed from"}[install]
	logf(fmt.Sprintf("✅ %s: DLL overrides %s user.reg (the bottle must be closed while this runs)", name, where))
	return true
}

type BottleStatus struct {
	State             string // "installed", "not installed" or "partial"
	Ours, DLLs        int
	Native, Overrides int
}

func (s BottleStatus) String() string {
	if s.State == "partial" {
		return fmt.Sprintf("partial: %d/%d DLLs, %d/%d overrides on disk", s.Ours, s.DLLs, s.Native, s.Overrides)
	}
	return s.State
}

func bottleStatus(bottle string) BottleStatus {
	targets := dllTargets(bottle)
	s := BottleStatus{DLLs: len(targets), Overrides: len(xinputNames)}
	for _, t := range targets {
		if isOurs(t.path) {
			s.Ours++
		}
	}
	ov := readOverrides(bottle)
	for _, n := range xinputNames {
		if v := ov[n]; strings.HasPrefix(v, "native") || v == "n" {
			s.Native++
		}
	}
	switch {
	case s.Ours == s.DLLs && s.DLLs > 0 && s.Native == s.Overrides:
		s.State = "installed"
	case s.Ours == 0 && s.Native == 0:
		s.State = "not installed"
	default:
		s.State = "partial"
	}
	return s
}

// pickBottles resolves the bottle names given on the command line.
func pickBottles(names []string, all bool) ([]Bottle, string) {
	bottles := listBottles()
	if len(bottles) == 0 {
		return nil, fmt.Sprintf("No CrossOver bottles in %s\n", bottlesDir())
	}
	if all {
		return bottles, ""
	}
	if len(names) == 0 {
		if len(bottles) == 1 {
			return bottles, ""
		}
		var sb strings.Builder
		sb.WriteString("Several bottles found, name one (or use --all):\n")
		for _, b := range bottles {
			fmt.Fprintf(&sb, "  %s\n", b.Name)
		}
		return nil, sb.String()
	}
	var picked []Bottle
	for _, n := range names {
		found := -1
		for i, b := range bottles {
			if strings.EqualFold(b.Name, n) {
				found = i
				break
			}
		}
		if found < 0 {
			all := make([]string, len(bottles))
			for i, b := range bottles {
				all[i] = b.Name
			}
			return nil, fmt.Sprintf("Bottle '%s' not found. Bottles: %s\n", n, strings.Join(all, ", "))
		}
		picked = append(picked, bottles[found])
	}
	return picked, ""
}
