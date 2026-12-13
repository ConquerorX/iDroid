// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"crypto/md5"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blacktop/go-plist"
)

// gestaltKey is MobileGestalt's obfuscated name for a key: the base64 of the MD5 of
// "MGCopyAnswer" and the name, without padding.
func gestaltKey(name string) string {
	sum := md5.Sum([]byte("MGCopyAnswer" + name))
	return strings.TrimRight(base64.StdEncoding.EncodeToString(sum[:]), "=")
}

func TestIslandGestaltKeys(t *testing.T) {
	if got := gestaltKey("ArtworkTraits"); got != gestaltArtwork {
		t.Errorf("ArtworkTraits is %s, not %s", got, gestaltArtwork)
	}
	if got := gestaltKey("DeviceSupportsDynamicIsland"); got != gestaltIsland {
		t.Errorf("DeviceSupportsDynamicIsland is %s, not %s", got, gestaltIsland)
	}
}

// islandRoot is a root with a phone's MobileGestalt cache (an iPhone 14's artwork) and
// SpringBoard defaults with one setting of the user's.
func islandRoot(t *testing.T, cache bool) string {
	t.Helper()
	root := t.TempDir()
	if cache {
		writeTestPlist(t, filepath.Join(root, gestaltCache), map[string]any{
			"CacheVersion": "TEST",
			"CacheData":    []byte{1, 2, 3, 4},
			"CacheExtra": map[string]any{
				gestaltArtwork: map[string]any{
					"ArtworkDeviceIdiom":       "phone",
					artworkSubType:             uint64(2532),
					"ArtworkDeviceScaleFactor": uint64(3),
				},
				"someOtherAnswer": "kept",
			},
		}, 0o600)
	}
	writeTestPlist(t, filepath.Join(root, springBoardPrefs), map[string]any{"SBUserSetting": true}, 0o600)
	return root
}

func writeTestPlist(t *testing.T, path string, v map[string]any, mode os.FileMode) {
	t.Helper()
	b, err := plist.Marshal(v, plist.BinaryFormat)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, mode); err != nil {
		t.Fatal(err)
	}
}

func readPlist(t *testing.T, path string) map[string]any {
	t.Helper()
	m, _, err := readPlistMap(path)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func islandAnswers(t *testing.T, root string) (subType uint64, island any, fill any) {
	t.Helper()
	extra := readPlist(t, filepath.Join(root, gestaltCache))["CacheExtra"].(map[string]any)
	subType = extra[gestaltArtwork].(map[string]any)[artworkSubType].(uint64)
	island = extra[gestaltIsland]
	fill = readPlist(t, filepath.Join(root, springBoardPrefs))[islandFillOnGPU]
	return
}

func TestIslandOnOff(t *testing.T) {
	root := islandRoot(t, true)
	if err := applyIsland(root, true); err != nil {
		t.Fatal(err)
	}
	sub, island, fill := islandAnswers(t, root)
	if sub != islandSubType || island != true || fill != true {
		t.Fatalf("on: subtype %d, island %v, fill %v", sub, island, fill)
	}
	cache := readPlist(t, filepath.Join(root, gestaltCache))
	if cache["CacheExtra"].(map[string]any)["someOtherAnswer"] != "kept" || string(cache["CacheData"].([]byte)) != "\x01\x02\x03\x04" {
		t.Fatal("the cache's other contents changed")
	}
	if fi, _ := os.Stat(filepath.Join(root, gestaltCache)); fi.Mode().Perm() != 0o600 {
		t.Fatalf("cache mode %v", fi.Mode().Perm())
	}

	// Again: nothing to change, nothing written.
	before, _ := os.Stat(filepath.Join(root, gestaltCache))
	if err := applyIsland(root, true); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Stat(filepath.Join(root, gestaltCache)); !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("a second run wrote the cache again")
	}

	if err := applyIsland(root, false); err != nil {
		t.Fatal(err)
	}
	sub, island, fill = islandAnswers(t, root)
	if sub != 2532 || island != nil || fill != nil {
		t.Fatalf("off: subtype %d, island %v, fill %v", sub, island, fill)
	}
	if readPlist(t, filepath.Join(root, springBoardPrefs))["SBUserSetting"] != true {
		t.Fatal("the user's SpringBoard setting was lost")
	}
	if _, err := os.Stat(filepath.Join(root, islandStamp)); !os.IsNotExist(err) {
		t.Fatal("stamp left behind")
	}
}

// MobileGestalt writing its cache again (a new Data volume, a stale cache) loses the answers:
// the next run puts them back, and off still restores the iPhone 14's.
func TestIslandCacheRewritten(t *testing.T) {
	root := islandRoot(t, true)
	if err := applyIsland(root, true); err != nil {
		t.Fatal(err)
	}
	fresh := islandRoot(t, true)
	raw, _ := os.ReadFile(filepath.Join(fresh, gestaltCache))
	if err := os.WriteFile(filepath.Join(root, gestaltCache), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := applyIsland(root, true); err != nil {
		t.Fatal(err)
	}
	if sub, island, _ := islandAnswers(t, root); sub != islandSubType || island != true {
		t.Fatalf("again: subtype %d, island %v", sub, island)
	}
	if err := applyIsland(root, false); err != nil {
		t.Fatal(err)
	}
	if sub, _, _ := islandAnswers(t, root); sub != 2532 {
		t.Fatalf("off: subtype %d", sub)
	}
}

// Before MobileGestalt has written its cache only SpringBoard's default is set; the cache's
// part comes at the next run that finds one.
func TestIslandNoCacheYet(t *testing.T) {
	root := islandRoot(t, false)
	if err := applyIsland(root, true); err != nil {
		t.Fatal(err)
	}
	if readPlist(t, filepath.Join(root, springBoardPrefs))[islandFillOnGPU] != true {
		t.Fatal("no fill default")
	}
	fresh := islandRoot(t, true)
	raw, _ := os.ReadFile(filepath.Join(fresh, gestaltCache))
	os.MkdirAll(filepath.Dir(filepath.Join(root, gestaltCache)), 0o755)
	if err := os.WriteFile(filepath.Join(root, gestaltCache), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := applyIsland(root, true); err != nil {
		t.Fatal(err)
	}
	if sub, island, _ := islandAnswers(t, root); sub != islandSubType || island != true {
		t.Fatalf("subtype %d, island %v", sub, island)
	}
}

// Off on a root it never touched changes nothing, a default the user had set included.
func TestIslandOffUntouched(t *testing.T) {
	root := islandRoot(t, true)
	writeTestPlist(t, filepath.Join(root, springBoardPrefs), map[string]any{islandFillOnGPU: true}, 0o600)
	before, _ := os.ReadFile(filepath.Join(root, gestaltCache))
	if err := applyIsland(root, false); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(root, gestaltCache))
	if string(before) != string(after) {
		t.Fatal("cache changed")
	}
	if readPlist(t, filepath.Join(root, springBoardPrefs))[islandFillOnGPU] != true {
		t.Fatal("the user's own default was taken away")
	}
	// On and off again keeps it too: this did not add it.
	if err := applyIsland(root, true); err != nil {
		t.Fatal(err)
	}
	if err := applyIsland(root, false); err != nil {
		t.Fatal(err)
	}
	if readPlist(t, filepath.Join(root, springBoardPrefs))[islandFillOnGPU] != true {
		t.Fatal("the user's own default was taken away after on and off")
	}
}

func TestIslandNotAPhone(t *testing.T) {
	root := t.TempDir()
	writeTestPlist(t, filepath.Join(root, gestaltCache), map[string]any{
		"CacheExtra": map[string]any{gestaltArtwork: map[string]any{"ArtworkDeviceIdiom": "pad", artworkSubType: uint64(2266)}},
	}, 0o600)
	if err := applyIsland(root, true); err == nil {
		t.Fatal("an iPad's cache was taken")
	}
}
