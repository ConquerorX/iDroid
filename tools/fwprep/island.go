// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/blacktop/go-plist"
)

// The Dynamic Island on the iPhone's firmware, an option of the app's Settings (experimental):
// the app runs `fwprep island` before each boot of the phone, and boots its panel as an
// iPhone 14 Pro's, 1179 x 2556 at 460 ppi (PhoneDisplay.java).
//
// The firmware has the island's code on every iPhone; what decides it is MobileGestalt's
// answers, which its cache keeps (CacheExtra, under each key's obfuscated name: the base64 of
// the MD5 of "MGCopyAnswer" and the key's name, without padding):
//
//	ArtworkTraits.ArtworkDeviceSubType    the screen's artwork, 2556 for an iPhone 14 Pro's
//	DeviceSupportsDynamicIsland           true on a device with the island
//
// With these SpringBoard draws the island, but its idle pill is a CAGainMapLayer: on the
// phone's display its black comes from the display's gain map, which ikernel's framebuffer
// does not carry, so the pill would show only while it moves. SpringBoard's default
// SBAlwaysRenderSystemApertureFillOnGPU has it render the fill into the frame instead.
//
// What it changed is kept in a stamp, so that turning the option off puts back what was there.
// MobileGestalt writes its cache at the first boot of a Data volume, and again when it finds it
// stale: with no cache yet, the cache's part waits for the next boot.

const (
	islandStamp      = "private/var/idroid/island.json"
	gestaltCache     = "private/var/containers/Shared/SystemGroup/systemgroup.com.apple.mobilegestaltcache/Library/Caches/com.apple.MobileGestalt.plist"
	springBoardPrefs = "private/var/mobile/Library/Preferences/com.apple.springboard.plist"
	gestaltArtwork   = "oPeik/9e8lQWMszEjbPzng" // ArtworkTraits
	gestaltIsland    = "YlEtTtHlNesRBMal1CqRaA" // DeviceSupportsDynamicIsland
	artworkSubType   = "ArtworkDeviceSubType"
	islandSubType    = 2556 // iPhone 14 Pro: 1179 x 2556
	islandFillOnGPU  = "SBAlwaysRenderSystemApertureFillOnGPU"
)

type islandState struct {
	SubType uint64 `json:"subtype,omitempty"` // the cache's ArtworkDeviceSubType before; 0: not seen yet
	Fill    bool   `json:"fill,omitempty"`    // islandFillOnGPU was added to SpringBoard's defaults
}

func islandCmd(args []string) error {
	fl := flag.NewFlagSet("island", flag.ExitOnError)
	root := fl.String("root", "", "the root")
	on := fl.String("on", "", "yes or no")
	fl.Parse(args)
	if *root == "" || fl.NArg() != 0 || (*on != "yes" && *on != "no") {
		usage()
	}
	return applyIsland(*root, *on == "yes")
}

// applyIsland makes the root's island what on says, changing nothing where it is already.
func applyIsland(root string, on bool) error {
	stampPath := filepath.Join(root, islandStamp)
	var st islandState
	had := false
	if raw, err := os.ReadFile(stampPath); err == nil {
		had = json.Unmarshal(raw, &st) == nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if !on && !had {
		return nil // never turned on here
	}
	before := st
	if err := islandGestalt(filepath.Join(root, gestaltCache), on, &st); err != nil {
		return fmt.Errorf("MobileGestalt's cache: %w", err)
	}
	if err := islandSpringBoard(filepath.Join(root, springBoardPrefs), on, &st); err != nil {
		return fmt.Errorf("SpringBoard's defaults: %w", err)
	}
	if !on {
		if err := os.Remove(stampPath); err != nil && !os.IsNotExist(err) {
			return err
		}
		fmt.Println("island off")
		return nil
	}
	if had && st == before {
		return nil
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(stampPath), 0o755); err != nil {
		return err
	}
	fmt.Println("island on")
	return writeFileAtomic(stampPath, b)
}

// islandGestalt sets or restores the cache's two answers. A cache MobileGestalt has not written
// yet is left to it.
func islandGestalt(path string, on bool, st *islandState) error {
	cache, mode, err := readPlistMap(path)
	if os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	extra, ok := cache["CacheExtra"].(map[string]any)
	if !ok {
		return fmt.Errorf("no CacheExtra")
	}
	artwork, ok := extra[gestaltArtwork].(map[string]any)
	if !ok {
		return fmt.Errorf("no ArtworkTraits")
	}
	if idiom, _ := artwork["ArtworkDeviceIdiom"].(string); idiom != "phone" {
		return fmt.Errorf("not a phone's (ArtworkDeviceIdiom %q)", idiom)
	}
	cur, _ := artwork[artworkSubType].(uint64)
	changed := false
	if on {
		if cur != islandSubType {
			st.SubType = cur
			artwork[artworkSubType] = uint64(islandSubType)
			changed = true
		}
		if v, _ := extra[gestaltIsland].(bool); !v {
			extra[gestaltIsland] = true
			changed = true
		}
	} else {
		if st.SubType != 0 && cur == islandSubType {
			artwork[artworkSubType] = st.SubType
			changed = true
		}
		if _, ok := extra[gestaltIsland]; ok {
			delete(extra, gestaltIsland)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	out, err := plist.Marshal(cache, plist.BinaryFormat)
	if err != nil {
		return err
	}
	return writeFileAtomicMode(path, out, mode)
}

// islandSpringBoard adds SpringBoard's default, or takes it away where this added it.
func islandSpringBoard(path string, on bool, st *islandState) error {
	prefs, mode, err := readPlistMap(path)
	if os.IsNotExist(err) {
		if !on {
			return nil
		}
		prefs, mode = map[string]any{}, 0o600
	} else if err != nil {
		return err
	}
	v, present := prefs[islandFillOnGPU]
	if on {
		if b, _ := v.(bool); b {
			return nil
		}
		if !present {
			st.Fill = true
		}
		prefs[islandFillOnGPU] = true
	} else {
		if !st.Fill || !present {
			return nil
		}
		delete(prefs, islandFillOnGPU)
	}
	out, err := plist.Marshal(prefs, plist.BinaryFormat)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeFileAtomicMode(path, out, mode)
}

// readPlistMap reads a property list whose top is a dictionary, and the file's mode.
func readPlistMap(path string) (map[string]any, os.FileMode, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, 0, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	m := map[string]any{}
	if _, err := plist.Unmarshal(raw, &m); err != nil {
		return nil, 0, err
	}
	return m, fi.Mode().Perm(), nil
}
