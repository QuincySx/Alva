// INPUT: Explicit browser temporary root and private filesystem directory validation.
// OUTPUT: private browser temporary-root validation on supported native Unix.
// POS: [platform / native execution host] A browser profile root is same-owner private and never an existing user-browser directory.
//go:build darwin || linux

package browser

import "github.com/QuincySx/Alva/platform/system/privatefs"

func checkPrivate(path string) error { return privatefs.CheckDir(path) }
