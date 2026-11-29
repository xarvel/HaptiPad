package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// computerName is what the phone shows for this Mac.
func computerName() string {
	if runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, "scutil", "--get", "ComputerName").Output(); err == nil {
			if s := strings.TrimSpace(string(out)); s != "" {
				return s
			}
		}
	}
	h, _ := os.Hostname()
	if h = strings.Split(h, ".")[0]; h == "" {
		return "Mac"
	}
	return h
}

// primaryIP is the LAN address people type into the app when Bonjour does not work.
func primaryIP() string {
	c, err := net.Dial("udp4", "192.0.2.1:9") // TEST-NET: nothing is sent, only the route is chosen
	if err != nil {
		return ""
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.String()
}

// openURL opens a page in the default browser.
func openURL(url string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	return exec.Command(name, url).Start()
}

// Advertiser registers the bridge with Bonjour through the dns-sd tool that ships with macOS
// (avahi-publish-service elsewhere) and restarts it if it dies.
type Advertiser struct {
	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
}

func advertiseCommand(name string, port int) []string {
	v := fmt.Sprintf("v=%d", phoneVersion)
	if p, err := exec.LookPath("dns-sd"); err == nil {
		return []string{p, "-R", name, serviceType, "local", strconv.Itoa(port), v}
	}
	if p, err := exec.LookPath("avahi-publish-service"); err == nil {
		return []string{p, name, serviceType, strconv.Itoa(port), v}
	}
	return nil
}

// StartAdvertiser returns nil when there is no Bonjour tool; phones then need the address.
func StartAdvertiser(name string, port int, logf func(string)) *Advertiser {
	argv := advertiseCommand(name, port)
	if argv == nil {
		logf("⚠️  dns-sd not found: phones will not find this computer by themselves, type its address in the app")
		return nil
	}
	a := &Advertiser{stop: make(chan struct{}), done: make(chan struct{})}
	go a.loop(argv, logf)
	return a
}

func (a *Advertiser) loop(argv []string, logf func(string)) {
	defer close(a.done)
	for {
		cmd := exec.Command(argv[0], argv[1:]...)
		if err := cmd.Start(); err != nil {
			logf("⚠️  Bonjour: " + err.Error())
		} else {
			exited := make(chan struct{})
			go func() { _ = cmd.Wait(); close(exited) }()
			select {
			case <-a.stop:
				_ = cmd.Process.Signal(syscall.SIGTERM)
				select {
				case <-exited:
				case <-time.After(2 * time.Second):
					_ = cmd.Process.Kill()
					<-exited
				}
				return
			case <-exited:
				logf("⚠️  Bonjour registration stopped, restarting it")
			}
		}
		select {
		case <-a.stop:
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (a *Advertiser) Stop() {
	if a == nil {
		return
	}
	a.stopOnce.Do(func() { close(a.stop) })
	<-a.done
}
