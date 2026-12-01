//go:build !(darwin && cgo) && !windows

package ocr

import "context"

func available() bool { return false }

func status() string { return "not available on this system" }

func recognize(context.Context, string) ([][]Line, error) { return nil, ErrUnavailable }
