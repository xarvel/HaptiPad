package main

import "strings"

// Launchers and their helpers: Windows programs that read XInput for their own menus, or to match a
// controller they found as HID, but are not a game. Steam and Ubisoft Connect do it as soon as they
// run, so counting them as games would keep HaptiPad's DualSense away for the whole session, and
// games that read controllers through Windows.Gaming.Input, GameInput or DirectInput (which never load
// HaptiPad's DLL) would get no controller at all.
//
// A launcher that attaches through the DLL does not count as a game that has the phones: HaptiPad's
// DualSense stays, so such games can get it through Wine. While a player's virtual controller
// (HaptiPad's DualSense or OpenJoystickDriver's) is live, the launcher gets that player's slot empty
// from the DLL: Wine shows it the same controller as HID, and it sees the phone once.
//
// The names are the exe files the processes run, compared without regard to case. A game's own
// launcher with a generic name (launcher.exe) is left out on purpose: it stands for a game too often.
var launcherExes = map[string]bool{
	// Steam
	"steam.exe": true, "steamwebhelper.exe": true, "steamservice.exe": true,
	"gameoverlayui.exe": true, "gameoverlayui64.exe": true,
	// Ubisoft Connect
	"upc.exe": true, "uplaywebcore.exe": true, "ubisoftconnect.exe": true, "uplayservice.exe": true,
	"ubisoftgamelauncher.exe": true, "ubisoftgamelauncher64.exe": true,
	// Epic Games
	"epicgameslauncher.exe": true, "epicwebhelper.exe": true,
	// EA
	"eadesktop.exe": true, "eabackgroundservice.exe": true, "origin.exe": true, "originwebhelperservice.exe": true,
	// GOG Galaxy
	"galaxyclient.exe": true, "galaxyclient helper.exe": true, "galaxycommunication.exe": true,
	// Battle.net, Rockstar Games, Amazon Games
	"battle.net.exe": true, "rockstarservice.exe": true, "socialclubhelper.exe": true, "amazon games ui.exe": true,
	// the web view several launchers are built on
	"qtwebengineprocess.exe": true,
}

// isLauncher says whether a program that attached through the DLL is a launcher, by its exe name.
func isLauncher(exe string) bool {
	return launcherExes[strings.ToLower(strings.TrimSpace(exe))]
}
