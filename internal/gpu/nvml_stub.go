//go:build !(linux && cgo)

package gpu

import "errors"

// NewNVML is not available in this build.
func NewNVML(string) (Reader, error) {
	return nil, errors.New("real GPUs need a Linux build with cgo; use -sim")
}
