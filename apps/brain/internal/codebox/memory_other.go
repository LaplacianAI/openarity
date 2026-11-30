//go:build !linux && !darwin

package codebox

func available() int64 { return 0 }
