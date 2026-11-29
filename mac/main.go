// HaptiPad for Mac: the bridge between the HaptiPad phone app and the games (Mac games through a
// virtual controller, Windows games in CrossOver through the HaptiPad XInput DLL), the installer
// that puts that DLL into CrossOver bottles, and a menu bar icon. One binary without cgo: purego
// for the macOS calls, edwards25519 and x/crypto for pairing and encryption.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

var version = "0.1.0"

func main() { os.Exit(run(os.Args[1:])) }

func usage(w io.Writer) {
	fmt.Fprintf(w, `HaptiPad for Mac %s: your phone as a game controller for Mac games and for
Windows games in CrossOver.

  haptipad                  the menu bar icon and the bridge; puts HaptiPad into every bottle
                            (what double-clicking the app does)
  haptipad run              run the bridge in this terminal, without the icon
  haptipad bottles          list CrossOver bottles and whether HaptiPad is in them
  haptipad install [BOTTLE...] [--all] [--method auto|cli|file] [--crossover PATH]
  haptipad uninstall [BOTTLE...] [--all] [--method auto|cli|file] [--crossover PATH]
                            uninstall also keeps the app from putting it back
  haptipad forget           forget every paired phone (also in the running app)

Pairing a phone: the menu bar icon → Pair a Phone… shows a PIN; "haptipad run" prints one at
start, and Enter in its terminal prints a new one.

Bridge options (app and run): --port 47800 --game-port 47801 --name NAME --no-bonjour
app only: --login (do not open the menu) --crossover PATH
run only: --print-keys (show what the phone types instead of typing it)
          --no-pin (testing: PIN 000000, pairing always open, the Mac does not type)
`, version)
}

func run(args []string) int {
	clean := []string{}
	for _, a := range args {
		if !strings.HasPrefix(a, "-psn_") { // older macOS passed this to apps started from Finder
			clean = append(clean, a)
		}
	}
	args = clean
	if len(args) > 0 {
		switch args[0] {
		case "-version", "--version":
			fmt.Println(version)
			return 0
		case "-h", "-help", "--help":
			usage(os.Stdout)
			return 0
		}
	}
	cmd := "app"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "app":
		return cmdApp(args)
	case "run":
		return cmdRun(args)
	case "bottles":
		return cmdBottles()
	case "install":
		return cmdInstall(args, true)
	case "uninstall":
		return cmdInstall(args, false)
	case "pin":
		fmt.Println("HaptiPad makes a new PIN each time you pair: the menu bar icon → Pair a Phone…, or `haptipad run`.")
		return 0
	case "forget":
		return cmdForget()
	case "version":
		fmt.Println(version)
		return 0
	case "help":
		usage(os.Stdout)
		return 0
	}
	fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
	usage(os.Stderr)
	return 2
}

func addRunFlags(fs *flag.FlagSet) *runOptions {
	o := &runOptions{}
	fs.IntVar(&o.phonePort, "port", defaultPhonePort, "UDP port for the phone app")
	fs.IntVar(&o.gamePort, "game-port", defaultGamePort, "UDP port on 127.0.0.1 for games")
	fs.StringVar(&o.name, "name", "", "name the phone shows (default: this computer's name)")
	fs.BoolVar(&o.noPIN, "no-pin", false, "testing only: PIN 000000, pairing always open, the Mac does not type")
	fs.BoolVar(&o.noBonjour, "no-bonjour", false, "do not advertise the bridge (phones then need the address)")
	return o
}

func logLine(s string) { fmt.Printf("[%s] %s\n", time.Now().Format("15:04:05"), s) }

func cmdRun(args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	o := addRunFlags(fs)
	printKeys := fs.Bool("print-keys", false, "print what phones type in keyboard mode instead of typing it")
	if fs.Parse(args) != nil {
		return 2
	}
	cfgName := runConfigName(o.noPIN)
	if !o.noPIN {
		// one owner of config.json at a time: the app, or this bridge (then `haptipad forget` reaches it)
		lock, other, err := lockInstance(configDir())
		if err != nil {
			fmt.Fprintf(os.Stderr, "HaptiPad: %v\n", err)
			return 1
		}
		if lock == nil {
			fmt.Fprintf(os.Stderr, "HaptiPad is already running (pid %d). Quit it first, or pair phones from its menu.\n", other)
			return 1
		}
		defer lock.release()
	}
	cfg := loadConfig(filepath.Join(configDir(), cfgName))
	name := o.name
	if name == "" {
		name = computerName()
	}
	b, err := NewBridge(cfg, name, o.phonePort, o.gamePort, !o.noPIN, logLine)
	if err != nil {
		fmt.Printf("Cannot open the UDP ports: %v. Is HaptiPad already running?\n", err)
		return 1
	}
	if *printKeys {
		b.Keys = printSink{logLine}
	} else if o.noPIN {
		logLine("⌨️  --no-pin: the Mac does not type what phones send (--print-keys shows it)")
	} else if keys := newSystemKeySink(logLine); keys != nil {
		b.Keys = keys
		if ok, why := keys.Ready(); !ok && why == "accessibility" {
			logLine("⌨️  To type from the phone, allow this terminal in System Settings → Privacy & Security → Accessibility")
		}
	}
	var adv *Advertiser
	if !o.noBonjour {
		adv = StartAdvertiser(name, b.PhonePort, logLine)
	}
	ip := primaryIP()
	if ip == "" {
		ip = "?"
	}
	pin := b.OpenPairing() + "  (--no-pin: anyone on this network can pair)"
	if !o.noPIN {
		pin = pinDisplay(b.OpenPairing()) + "  (for a new phone, 5 minutes; Enter makes a new one later)"
		go func() { // Enter: pair another phone
			sc := bufio.NewScanner(os.Stdin)
			for sc.Scan() {
				logLine("PIN for a new phone: " + pinDisplay(b.OpenPairing()) + " (5 minutes)")
			}
		}()
	}
	fmt.Printf("HaptiPad bridge %s\n", version)
	fmt.Printf("  Computer: %s  (Bonjour %s)\n", name, serviceType)
	fmt.Printf("  Address:  %s:%d  (for manual entry in the app)\n", ip, b.PhonePort)
	fmt.Printf("  PIN:      %s\n", pin)
	fmt.Printf("  Games:    127.0.0.1:%d\n", b.GamePort)
	fmt.Println("Waiting for the phone. Ctrl+C to quit.")
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGUSR1, syscall.SIGUSR2)
	go func() {
		for s := range sig {
			switch s {
			case syscall.SIGUSR2: // haptipad forget
				b.Forget(0)
				logLine("Forgot every phone: each one pairs again with a new PIN")
			case syscall.SIGUSR1: // HaptiPad.app opened while this runs
				logLine("PIN for a new phone: " + pinDisplay(b.OpenPairing()) + " (5 minutes)")
			default:
				b.Stop()
				return
			}
		}
	}()
	b.Run()
	adv.Stop()
	fmt.Println("\nBye")
	return 0
}

func cmdApp(args []string) int {
	fs := flag.NewFlagSet("app", flag.ContinueOnError)
	o := addRunFlags(fs)
	atLogin := fs.Bool("login", false, "started at login: do not open the menu")
	fs.BoolVar(atLogin, "no-browser", false, "the same as --login (what HaptiPad 0.2 put into the login item)")
	crossover := fs.String("crossover", "", "path to CrossOver.app if it is not in /Applications")
	if fs.Parse(args) != nil {
		return 2
	}
	if o.noPIN {
		fmt.Fprintln(os.Stderr, "--no-pin is for `haptipad run` only")
		return 2
	}
	lock, other, err := lockInstance(configDir())
	if err != nil {
		fmt.Fprintf(os.Stderr, "HaptiPad: %v\n", err)
		return 1
	}
	if lock == nil { // opened again while it runs: the running one opens its menu
		if other > 0 {
			_ = syscall.Kill(other, syscall.SIGUSR1)
		}
		return 0
	}
	logs := &logBuffer{w: openLogFile()}
	if isTerminal() {
		logs.w = io.MultiWriter(nonNil(logs.w), os.Stdout)
	}
	app := newApp(loadConfig(filepath.Join(configDir(), "config.json")), *o, *crossover, logs, newSystemKeySink(logs.Add))
	app.logf("HaptiPad %s on %s", version, app.name)
	if loginItemEnabled() {
		_ = setLoginItem(true) // the app may have moved since the login item was written
	}
	go app.runBridge()
	go app.watchBottles()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGUSR1, syscall.SIGUSR2)
	go func() {
		for s := range sig {
			if s == syscall.SIGUSR1 {
				requestMenu()
				continue
			}
			if s == syscall.SIGUSR2 { // `haptipad forget`
				app.forget(0)
				continue
			}
			app.shutdown()
			os.Exit(0)
		}
	}()
	if err := runTray(app, !*atLogin); err != nil {
		app.logf("⚠️  No menu bar icon: %v. HaptiPad keeps working without it.", err)
		<-app.quit
	}
	app.shutdown()
	return 0
}

func nonNil(w io.Writer) io.Writer {
	if w == nil {
		return io.Discard
	}
	return w
}

func isTerminal() bool {
	st, err := os.Stdout.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func cmdBottles() int {
	bottles := listBottles()
	if len(bottles) == 0 {
		fmt.Printf("No CrossOver bottles in %s\n", bottlesDir())
		return 1
	}
	for _, b := range bottles {
		fmt.Printf("%-32s %-6s %s\n", b.Name, bottleArch(b.Path), bottleStatus(b.Path))
	}
	return 0
}

func cmdInstall(args []string, install bool) int {
	name := map[bool]string{true: "install", false: "uninstall"}[install]
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	all := fs.Bool("all", false, "every bottle")
	method := fs.String("method", "auto", "how to set the DLL overrides: auto, cli (CrossOver's reg) or file (edit user.reg)")
	crossover := fs.String("crossover", "", "path to CrossOver.app if it is not in /Applications")
	var names []string
	for { // flags and bottle names in any order
		if fs.Parse(args) != nil {
			return 2
		}
		if fs.NArg() == 0 {
			break
		}
		names = append(names, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if *method != "auto" && *method != "cli" && *method != "file" {
		fmt.Fprintln(os.Stderr, "--method must be auto, cli or file")
		return 2
	}
	bottles, msg := pickBottles(names, *all)
	if bottles == nil {
		fmt.Print(msg)
		return 1
	}
	wine := ""
	if *method != "file" {
		wine, _ = crossoverWine(*crossover)
	}
	ok := true
	for _, b := range bottles {
		// the app keeps HaptiPad in every bottle that is not switched off
		if err := setBottleOff(b.Path, !install); err != nil {
			logLine(fmt.Sprintf("❌ %s: %v", b.Name, err))
			ok = false
			continue
		}
		var r bool
		if install {
			r = installBottle(b.Path, *method, wine, logLine)
		} else {
			r = uninstallBottle(b.Path, *method, wine, logLine)
		}
		ok = r && ok
	}
	if !ok {
		return 1
	}
	if install {
		fmt.Println("Done. Open HaptiPad (or run `haptipad run`), then start the game.")
	}
	return 0
}

// runConfigName: phones that paired with a --no-pin bridge (PIN 000000, anyone could) never get
// into the real list, nor learn this Mac's real id.
func runConfigName(noPIN bool) string {
	if noPIN {
		return "config-no-pin.json"
	}
	return "config.json"
}

// cmdForget forgets every phone, in a running app or `haptipad run` too (it holds the keys in
// memory, so the file alone is not enough), and waits until that copy has done it.
func cmdForget() int {
	path := filepath.Join(configDir(), "config.json")
	lock, other, err := lockInstance(configDir())
	if err != nil {
		fmt.Fprintf(os.Stderr, "HaptiPad: %v\n", err)
		return 1
	}
	if lock != nil {
		loadConfig(path).ForgetAll()
		lock.release()
		fmt.Println("Every phone pairs again with a new PIN.")
		return 0
	}
	if other <= 0 {
		fmt.Fprintln(os.Stderr, "HaptiPad is running, but which process it is is unknown: quit it, then run haptipad forget again.")
		return 1
	}
	if err := syscall.Kill(other, syscall.SIGUSR2); err != nil {
		fmt.Fprintf(os.Stderr, "HaptiPad is running (pid %d) but did not get the message: %v\n", other, err)
		return 1
	}
	for i := 0; i < 30; i++ {
		if peekPhoneCount(path) == 0 {
			fmt.Println("Every phone pairs again with a new PIN (the running HaptiPad forgot them).")
			return 0
		}
		time.Sleep(100 * time.Millisecond)
	}
	fmt.Fprintln(os.Stderr, "HaptiPad got the request but did not confirm it within 3 s: check Paired Phones in its menu.")
	return 1
}
