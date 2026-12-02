//go:build !linux && !darwin

package codebox

import "errors"

func protect(int64) (<-chan struct{}, error) {
	return nil, errors.New("code cells run on Linux, and on macOS for development")
}
