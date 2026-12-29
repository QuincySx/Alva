//go:build !darwin

package caffeinate

func startPlatformAssertion(_ Mode) (func(), error) {
	return func() {}, nil
}
