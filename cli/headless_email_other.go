//go:build !darwin && !linux && !windows

package main

import "context"

func localHeadlessEmail(context.Context) string { return "" }
