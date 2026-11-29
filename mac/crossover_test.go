package main

// install / uninstall against fake CrossOver bottles.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var placeholder = []byte("MZ Wine placeholder DLL")

const userRegFixture = `WINE REGISTRY Version 2
;; All keys relative to \\User\\S-1-5-21-0-0-0-1000

#arch=win64

[Software\\Wine\\DllOverrides] 1700000000
#time=1da00000000000
"d3d11"="native"
"xinput1_3"="builtin"

[Software\\Wine\\X11 Driver] 1700000000
"Decorated"="Y"
`

// fakeWine stands in for CrossOver's bin/wine: --bottle NAME reg import|query ...
// It keeps the "registry" in fake-registry.txt and logs every call to fake-wine-calls.txt.
func fakeWine(args []string) int {
	if len(args) < 4 || args[0] != "--bottle" {
		fmt.Fprintln(os.Stderr, "fake wine: bad arguments", args)
		return 2
	}
	bottle := filepath.Join(os.Getenv("HAPTIPAD_BOTTLES_DIR"), args[1])
	f, _ := os.OpenFile(filepath.Join(bottle, "fake-wine-calls.txt"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	fmt.Fprintln(f, strings.Join(args[2:], " "))
	f.Close()
	state := filepath.Join(bottle, "fake-registry.txt")
	values := map[string]string{}
	if data, err := os.ReadFile(state); err == nil {
		for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if k, v, ok := strings.Cut(l, "="); ok {
				values[k] = v
			}
		}
	}
	switch {
	case args[2] == "reg" && args[3] == "import":
		winPath := args[4]
		if !strings.HasPrefix(winPath, `C:\`) {
			return 3
		}
		data, err := os.ReadFile(filepath.Join(bottle, "drive_c", winPath[3:]))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		for _, l := range strings.Split(string(data), "\r\n") {
			if !strings.HasPrefix(l, `"`) {
				continue
			}
			k, v, _ := strings.Cut(l, "=")
			k = strings.Trim(k, `"`)
			if v == "-" {
				delete(values, k)
			} else {
				values[k] = strings.Trim(v, `"`)
			}
		}
		keys := make([]string, 0, len(values))
		for k := range values {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var sb strings.Builder
		for _, k := range keys {
			fmt.Fprintf(&sb, "%s=%s\n", k, values[k])
		}
		_ = os.WriteFile(state, []byte(sb.String()), 0o644)
	case args[2] == "reg" && args[3] == "query":
		for k, v := range values {
			fmt.Printf("    %s    REG_SZ    %s\n", k, v)
		}
	default:
		return 3
	}
	return 0
}

func makeBottle(t *testing.T, root, name, arch string) string {
	b := filepath.Join(root, name)
	win := filepath.Join(b, "drive_c", "windows")
	must(t, os.MkdirAll(filepath.Join(win, "system32"), 0o755))
	if arch == "win64" {
		must(t, os.MkdirAll(filepath.Join(win, "syswow64"), 0o755))
	}
	must(t, os.WriteFile(filepath.Join(b, "system.reg"), []byte("WINE REGISTRY Version 2\n;; All keys relative to \\\\Machine\n\n#arch="+arch+"\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(b, "user.reg"), []byte(strings.Replace(userRegFixture, "win64", arch, 1)), 0o644))
	must(t, os.WriteFile(filepath.Join(win, "system32", "xinput1_3.dll"), placeholder, 0o644))
	return b
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) []byte {
	t.Helper()
	data, err := os.ReadFile(p)
	must(t, err)
	return data
}

type bottles struct {
	root, steam, old string
	log              *memLog
}

func setupBottles(t *testing.T) *bottles {
	root := filepath.Join(t.TempDir(), "Bottles")
	must(t, os.MkdirAll(root, 0o755))
	t.Setenv("HAPTIPAD_BOTTLES_DIR", root)
	return &bottles{root, makeBottle(t, root, "Steam", "win64"), makeBottle(t, root, "Old Games", "win32"), &memLog{}}
}

func dll(t *testing.T, arch string) []byte {
	data, err := dllData(arch)
	must(t, err)
	mustf(t, bytes.Contains(data, []byte(dllMarker)), "the embedded %s DLL has no marker", arch)
	return data
}

func TestBottlesAreFoundWithTheirArch(t *testing.T) {
	bs := setupBottles(t)
	list := listBottles()
	mustf(t, len(list) == 2 && list[0].Name == "Old Games" && list[1].Name == "Steam", "bottles %v", list)
	mustf(t, bottleArch(bs.steam) == "win64" && bottleArch(bs.old) == "win32", "arch")
	mustf(t, bottleStatus(bs.steam).String() == "not installed", "status %v", bottleStatus(bs.steam))
}

func TestInstallAndUninstallByEditingUserReg(t *testing.T) {
	bs := setupBottles(t)
	mustf(t, installBottle(bs.steam, "file", "", bs.log.add), "install failed: %s", bs.log.text())
	win := filepath.Join(bs.steam, "drive_c", "windows")
	x64, x86 := dll(t, "x64"), dll(t, "x86")
	for _, n := range xinputNames {
		mustf(t, bytes.Equal(read(t, filepath.Join(win, "system32", n+".dll")), x64), "system32/%s is not the x64 DLL", n)
		mustf(t, bytes.Equal(read(t, filepath.Join(win, "syswow64", n+".dll")), x86), "syswow64/%s is not the x86 DLL", n)
	}
	mustf(t, bytes.Equal(read(t, filepath.Join(win, "system32", "xinput1_3.dll.haptipad-orig")), placeholder), "original not kept")
	ov := readOverrides(bs.steam)
	mustf(t, ov["d3d11"] == "native", "other overrides must stay: %v", ov)
	for _, n := range xinputNames {
		mustf(t, ov[n] == "native,builtin", "override %s = %q", n, ov[n])
	}
	text := string(read(t, filepath.Join(bs.steam, "user.reg")))
	mustf(t, strings.Count(text, `[Software\\Wine\\DllOverrides]`) == 1, "one overrides section expected:\n%s", text)
	mustf(t, strings.Contains(text, `"Decorated"="Y"`), "other sections must stay")
	mustf(t, fileExists(filepath.Join(bs.steam, "user.reg.haptipad-bak")), "user.reg backup missing")
	mustf(t, bottleStatus(bs.steam).State == "installed", "status %v", bottleStatus(bs.steam))

	// a second install keeps the very first backup
	mustf(t, installBottle(bs.steam, "file", "", bs.log.add), "second install failed")
	mustf(t, bytes.Equal(read(t, filepath.Join(win, "system32", "xinput1_3.dll.haptipad-orig")), placeholder), "backup overwritten")

	mustf(t, uninstallBottle(bs.steam, "file", "", bs.log.add), "uninstall failed: %s", bs.log.text())
	mustf(t, bytes.Equal(read(t, filepath.Join(win, "system32", "xinput1_3.dll")), placeholder), "original not restored")
	mustf(t, !fileExists(filepath.Join(win, "system32", "xinput1_4.dll")), "our xinput1_4 left behind")
	mustf(t, !fileExists(filepath.Join(win, "syswow64", "xinput1_3.dll")), "our syswow64 DLL left behind")
	ov = readOverrides(bs.steam)
	mustf(t, len(ov) == 1 && ov["d3d11"] == "native", "overrides after uninstall: %v", ov)
	mustf(t, bottleStatus(bs.steam).State == "not installed", "status %v", bottleStatus(bs.steam))
}

func Test32BitBottleGetsThe32BitDLL(t *testing.T) {
	bs := setupBottles(t)
	mustf(t, installBottle(bs.old, "file", "", bs.log.add), "install failed")
	got := read(t, filepath.Join(bs.old, "drive_c", "windows", "system32", "xinput1_4.dll"))
	mustf(t, bytes.Equal(got, dll(t, "x86")), "a 32-bit bottle needs the x86 DLL")
}

func TestUserRegWithoutOverridesSection(t *testing.T) {
	bs := setupBottles(t)
	reg := filepath.Join(bs.steam, "user.reg")
	must(t, os.WriteFile(reg, []byte("WINE REGISTRY Version 2\n\n#arch=win64\n"), 0o644))
	must(t, editUserReg(reg, []regValue{{name: "xinput1_3", value: "native,builtin"}}))
	ov := readOverrides(bs.steam)
	mustf(t, len(ov) == 1 && ov["xinput1_3"] == "native,builtin", "overrides %v", ov)
	must(t, editUserReg(reg, []regValue{{name: "xinput1_3", remove: true}}))
	mustf(t, len(readOverrides(bs.steam)) == 0, "override not removed")
}

func fakeCrossOver(t *testing.T, name, script string) (app, wine string) {
	app = filepath.Join(t.TempDir(), name)
	wine = filepath.Join(app, "Contents", "SharedSupport", "CrossOver", "bin", "wine")
	must(t, os.MkdirAll(filepath.Dir(wine), 0o755))
	must(t, os.WriteFile(wine, []byte(script), 0o755))
	return app, wine
}

func TestInstallThroughCrossOverReg(t *testing.T) {
	bs := setupBottles(t)
	self, err := os.Executable()
	must(t, err)
	app, wine := fakeCrossOver(t, "CrossOver.app", fmt.Sprintf("#!/bin/sh\nHAPTIPAD_FAKE_WINE=1 exec '%s' \"$@\"\n", self))
	found, foundApp := crossoverWine(app)
	mustf(t, found == wine && foundApp == app, "crossoverWine = %q %q", found, foundApp)

	mustf(t, installBottle(bs.steam, "auto", found, bs.log.add), "install failed: %s", bs.log.text())
	calls := strings.Split(strings.TrimSpace(string(read(t, filepath.Join(bs.steam, "fake-wine-calls.txt")))), "\n")
	mustf(t, calls[0] == `reg import C:\haptipad-overrides.reg`, "first call %q", calls[0])
	mustf(t, strings.HasPrefix(calls[1], `reg query HKCU\Software\Wine\DllOverrides`), "second call %q", calls[1])
	mustf(t, !fileExists(filepath.Join(bs.steam, "drive_c", "haptipad-overrides.reg")), "temp .reg left behind")
	registry := string(read(t, filepath.Join(bs.steam, "fake-registry.txt")))
	for _, n := range xinputNames {
		mustf(t, strings.Contains(registry, n+"=native,builtin"), "%s missing from %q", n, registry)
	}

	mustf(t, uninstallBottle(bs.steam, "auto", found, bs.log.add), "uninstall failed: %s", bs.log.text())
	mustf(t, string(read(t, filepath.Join(bs.steam, "fake-registry.txt"))) == "", "overrides left in the registry")
}

func TestCrossOverFailureIsReported(t *testing.T) {
	bs := setupBottles(t)
	_, wine := fakeCrossOver(t, "Broken.app", "#!/bin/sh\necho 'wineserver: cannot start' >&2\nexit 1\n")
	mustf(t, !installBottle(bs.steam, "cli", wine, bs.log.add), "a failing reg import must fail the install")
	mustf(t, strings.Contains(bs.log.text(), "cannot start"), "the reason must be shown: %s", bs.log.text())
}

func TestPickBottles(t *testing.T) {
	setupBottles(t)
	got, _ := pickBottles(nil, false)
	mustf(t, got == nil, "two bottles and no name must ask which one")
	got, _ = pickBottles([]string{"steam"}, false)
	mustf(t, len(got) == 1 && got[0].Name == "Steam", "by name, any case: %v", got)
	got, _ = pickBottles(nil, true)
	mustf(t, len(got) == 2, "--all")
	got, msg := pickBottles([]string{"nope"}, false)
	mustf(t, got == nil && strings.Contains(msg, "Old Games, Steam"), "unknown bottle: %q", msg)
}

func TestARunningGameKeepsItsLoadedDLL(t *testing.T) {
	bs := setupBottles(t)
	dllPath := filepath.Join(bs.steam, "drive_c", "windows", "system32", "xinput1_3.dll")
	loaded, err := os.Open(dllPath) // like a game that has it mapped
	must(t, err)
	defer loaded.Close()
	mustf(t, installBottle(bs.steam, "file", "", bs.log.add), "install failed")
	got := make([]byte, 64)
	n, _ := loaded.ReadAt(got, 0)
	mustf(t, bytes.Equal(got[:n], placeholder), "the loaded file changed under the game: %q", got[:n])
	mustf(t, bytes.Equal(read(t, dllPath), dll(t, "x64")), "the new DLL is not in place")
	matches, _ := filepath.Glob(filepath.Join(bs.steam, "drive_c", "windows", "*", "*.haptipad-new"))
	mustf(t, len(matches) == 0, "temporary files left: %v", matches)
}
