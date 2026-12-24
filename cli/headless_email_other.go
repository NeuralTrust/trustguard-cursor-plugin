//go:build !darwin

package main

import "context"

func localHeadlessEmail(context.Context) string { return "" }
