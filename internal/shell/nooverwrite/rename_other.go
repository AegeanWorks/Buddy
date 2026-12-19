//go:build !windows && !(linux && (amd64 || arm64))

package nooverwrite

import "errors"

func renameNoReplace(src, dst string) error {
	return errors.New("nooverwrite: atomic no-replace rename unsupported on this platform")
}
