// INPUT: Installed bundle executable, bounded explicit Resources launch manifest and existing bootstrap external snapshots
// OUTPUT: No-argument bundle launch options, a shared owner-only (0700) per-user default and approved per-engine PATH without ambient configuration discovery
// POS: [L7 Hub product] Resolves the installed bundle profile and the data directory shared with explicit --use-app-data launches
//go:build desktop

package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/platform/system/strictjson"
)

const desktopLaunchProfileName = "alva-launch.json"

type desktopLaunchProfile struct {
	Version             int                                   `json:"version"`
	Arguments           []string                              `json:"arguments"`
	ExternalEnvironment map[string]desktopExternalEnvironment `json:"external_environment"`
	// Bundle is set by the loader, never by JSON, when the executable really runs
	// from *.app/Contents/MacOS with no terminal arguments.
	Bundle bool `json:"-"`
}

// userDataDirectory resolves the default for installed bundles and explicit
// --use-app-data launches. Tests substitute an isolated path.
var userDataDirectory = func() (string, error) {
	base, err := os.UserConfigDir() // ~/Library/Application Support on macOS
	if err != nil || !filepath.IsAbs(base) {
		return "", errors.New("cannot resolve the current user's application data directory; pass --data-dir")
	}
	return bundleDataDirectory(filepath.Join(base, "Alva")), nil
}

// bundleDataDirectory keeps earlier Go builds' data visible: developer builds
// stored the product under Alva/go-hub, while bundles default to Alva itself.
// Until the default root holds a product database, an existing go-hub product
// is used in place — nothing is copied, moved or converted.
func bundleDataDirectory(root string) string {
	if _, err := os.Stat(filepath.Join(root, "product", "product.sqlite")); err == nil {
		return root
	}
	legacy := filepath.Join(root, "go-hub")
	if _, err := os.Stat(filepath.Join(legacy, "product", "product.sqlite")); err == nil {
		return legacy
	}
	return root
}

// bundleExecutable reports a canonical executable inside *.app/Contents/MacOS.
func bundleExecutable(canonical string) bool {
	macOS := filepath.Dir(canonical)
	contents := filepath.Dir(macOS)
	return filepath.Base(macOS) == "MacOS" && filepath.Base(contents) == "Contents" && filepath.Ext(filepath.Dir(contents)) == ".app"
}

// launchedAsBundle is a no-argument start of an installed *.app: the person
// double-clicked it and cannot see stderr.
func launchedAsBundle(executable string, args []string) bool {
	if len(args) != 0 {
		return false
	}
	canonical, err := filepath.EvalSymlinks(executable)
	return err == nil && bundleExecutable(canonical)
}

// keepBundleDataDirectoryPrivate keeps the bundle's own default data
// directory owner-only (0700). A directory another tool or a copy left group
// or world accessible is tightened when it is a real directory this user can
// change; anything else is left for the strict private check to refuse. It is
// never applied to an explicit --data-dir.
func keepBundleDataDirectoryPrivate(directory string) {
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 == 0 {
		return
	}
	_ = os.Chmod(directory, 0700)
}

type desktopExternalEnvironment struct {
	Path string `json:"PATH"`
}

func loadDesktopLaunchProfile(executable string, args []string) (desktopLaunchProfile, error) {
	launch := desktopLaunchProfile{Arguments: args}
	// An explicit terminal invocation never merges installed defaults.
	if len(args) != 0 {
		return launch, nil
	}
	canonical, err := filepath.EvalSymlinks(executable)
	if err != nil {
		return launch, errors.New("desktop executable unavailable")
	}
	if !bundleExecutable(canonical) {
		return launch, nil
	}
	contents := filepath.Dir(filepath.Dir(canonical))
	launch.Bundle = true
	manifest := filepath.Join(contents, "Resources", desktopLaunchProfileName)
	info, err := os.Lstat(manifest)
	if os.IsNotExist(err) {
		// No profile: a bundle starts with product defaults (per-user data directory).
		return launch, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return launch, errors.New("installed desktop requires a regular Resources/alva-launch.json launch profile of at most 64 KiB")
	}
	file, err := os.Open(manifest)
	if err != nil {
		return launch, errors.New("installed desktop launch profile unavailable")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, (64<<10)+1))
	if err != nil || len(data) > 64<<10 || strictjson.ValidateObject(data, &launch) != nil || json.Unmarshal(data, &launch) != nil || launch.Version != 1 {
		return desktopLaunchProfile{}, errors.New("installed desktop launch profile requires strict version 1 JSON")
	}
	launch.Bundle = true
	for _, arg := range launch.Arguments {
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if name == "api-key-stdin" || name == "startup-secrets-stdin" {
			return desktopLaunchProfile{}, errors.New("installed desktop launch profile cannot request stdin secrets")
		}
	}
	return launch, nil
}

func applyDesktopLaunchEnvironment(external []bootstrap.ExternalEngine, environment map[string]desktopExternalEnvironment) error {
	for vendor, entry := range environment {
		if entry.Path == "" || strings.ContainsAny(entry.Path, "\x00\r\n") {
			return errors.New("installed desktop external PATH must contain explicit absolute directories")
		}
		for _, directory := range filepath.SplitList(entry.Path) {
			if !filepath.IsAbs(directory) {
				return errors.New("installed desktop external PATH must contain explicit absolute directories")
			}
		}
		found := false
		for i := range external {
			if external[i].Vendor == vendor && external[i].ApprovedHostAccess {
				external[i].Env = map[string]string{"PATH": entry.Path}
				found = true
			}
		}
		if !found {
			return errors.New("installed desktop external environment requires its corresponding approved executable")
		}
	}
	return nil
}
