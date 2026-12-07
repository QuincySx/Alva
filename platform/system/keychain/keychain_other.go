//go:build !darwin

package keychain

func system(string) (Vault, error) { return nil, ErrUnsupported }
