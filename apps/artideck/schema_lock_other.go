//go:build !unix

package artideck

func lockDeckFile(string) (func(), error) {
	return func() {}, nil
}
